package service

import (
	"slices"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestJoinedAudienceOnlySyncsAcceptedParticipantsToChat(t *testing.T) {
	rows := []bson.M{
		{"userId": "host", "status": "accepted"},
		{"userId": "member", "status": "accepted"},
	}
	for _, kind := range []string{"invite", "approval", "waitlist", "payment"} {
		rows = append(rows, bson.M{"userId": kind, "status": "pending", "requestKind": kind})
	}
	for _, invited := range []bool{false, true} {
		db := testdb.Offline(t, testdb.Rows("users", bson.M{"name": "Member"}), testdb.Rows("activityResources"))
		change := &EventApproval{Event: bson.M{"sourceId": "event", "creatorUserId": "host"}}
		result, status := joinedAudience(t.Context(), db.DB, change, rows, "member", invited)
		if status != 200 || result == nil || !slices.Equal(result.Accepted, []string{"host", "member"}) {
			t.Fatalf("invitation=%v: %d, %+v", invited, status, result)
		}
	}
}

func TestManagedMemberTransitions(t *testing.T) {
	m := ManagedMemberAction{Kind: "subEvent", Actor: "member", Target: "member", Action: "accept", Current: bson.M{"status": "pending", "pendingSource": "admin", "requestKind": "invite", "invitedByUserId": "peer"}, ApproveFirst: true}
	if p, _ := m.patch("now"); p["status"] != "pending" || p["requestKind"] != "approval" || p["invitedByUserId"] != "peer" {
		t.Fatal("peer invitation must wait for a manager")
	}
	m.ApproveFirst = false
	if p, _ := m.patch("now"); p["status"] != "accepted" {
		t.Fatal(p)
	} else if inviter, written := p["invitedByUserId"]; written && inviter != "peer" {
		t.Fatal("approval cleared the inviter", p)
	}
	m.Current = bson.M{"status": "pending", "requestKind": "payment"}
	m.Manager = true
	if p, _ := m.patch("now"); p != nil {
		t.Fatal("payment bypassed")
	}
	m.Current = bson.M{"status": "accepted", "role": "Admin"}
	m.Stored = m.Current
	m.Action = "step-down-admin"
	if p, _ := m.patch("now"); p != nil {
		t.Fatal("last admin left")
	}
	m.Successor = true
	if p, _ := m.patch("now"); p["role"] != "Member" {
		t.Fatal("successor not recognized")
	}
	m.Kind = "asset"
	m.Action = "remove"
	m.Manager = false
	m.Current = bson.M{"status": "accepted", "role": "Member"}
	m.Stored = m.Current
	if p, _ := m.patch("now"); p != nil {
		t.Fatal("asset member removed own booking")
	}
	m.Kind = "group"
	if p, _ := m.patch("now"); p["status"] != "deleted" {
		t.Fatal("member cannot leave group")
	}
}

func TestEventChatStatusIncludesOrganizersWithoutSeats(t *testing.T) {
	rows := []bson.M{
		{"userId": "host", "status": "accepted", "organizerOnly": true, "role": "Admin"},
		{"userId": "member", "status": "accepted"},
		{"userId": "pending", "status": "pending"},
		{"userId": "excluded", "status": "disqualified"},
	}
	snapshot := rosterSnapshot("event", "room", bson.M{}, rows, nil, true)
	if got := eventChatMembers(snapshot); !slices.Equal(got, []string{"member", "host"}) {
		t.Fatalf("unexpected chat roster: %v", got)
	}
}

func TestManagedMemberLeaveSyncsOnlyTheRemovedParticipation(t *testing.T) {
	for _, tc := range []struct {
		role, status string
		calls        int
	}{
		{"Member", "accepted", 1},
		{"Member", "deleted", 1},
		{"Manager", "accepted", 0},
		{"Admin", "accepted", 0},
	} {
		member := bson.M{"_id": "m", "userId": "guest", "role": tc.role, "status": tc.status, "updatedUser": "guest"}
		db := testdb.Offline(t, testdb.Rows("activityMembers", member), testdb.Written(1))
		q := dto.MembersRequest{Owner: dto.MemberOwner{Kind: "group", ID: "team"}, Action: "remove", TargetUserID: "guest"}
		calls := 0
		_, code := ApplyManagedAction(t.Context(), db.DB, bson.M{"userId": "guest"}, q, nil, func(m *ManagedMemberAction) error {
			if m.Kind != "group" || m.ID != "team" || m.Target != "guest" {
				t.Fatal(m)
			}
			calls++
			return nil
		})
		if code != 200 || calls != tc.calls {
			t.Fatalf("%+v: status %d, chat syncs %d", tc, code, calls)
		}
	}
}

func TestTournamentDepartureRefreshesOnlyTheAffectedRoom(t *testing.T) {
	distinct := func(ids ...string) bson.D { return bson.D{{Key: "ok", Value: 1}, {Key: "values", Value: ids}} }
	room := roomOwner("event", "stage", "team")
	event := bson.M{"sourceId": room, "status": "A"}
	peer := bson.M{"userId": "peer", "role": "Member", "status": "accepted"}
	fixture := testdb.Offline(t,
		distinct(room, roomOwner("event", "stage", "other")), distinct(room), testdb.Written(1),
		testdb.Rows("events", event), testdb.Rows("activityMembers", peer), testdb.Written(1), testdb.Rows("events", event))
	rooms, err := removeTournamentParticipation(t.Context(), fixture.DB, "event", "guest", "guest", "now")
	if err != nil || len(rooms) != 1 || rooms[0].Event["sourceId"] != room || !slices.Equal(rooms[0].Accepted, []string{"peer"}) {
		t.Fatal(err, rooms)
	}
	if len(fixture.Commands) != 7 || fixture.Commands[2].Lookup("updates", "0", "q", "userId").StringValue() != "guest" {
		t.Fatal(fixture.Commands)
	}
}

func TestAcceptedChildRoomsOnlyRestoresFormerMembers(t *testing.T) {
	tree := []bson.M{
		{"ownerType": "event", "ownerId": "parent", "status": "accepted"},
		{"ownerType": "subEvent", "ownerId": "parent:s", "status": "accepted"},
		{"ownerType": "group", "ownerId": "parent:s:g", "status": "suppressed", "statusBeforeSuppression": "accepted"},
		{"ownerType": "group", "ownerId": "parent:s:pending", "status": "suppressed", "statusBeforeSuppression": "pending"},
		{"ownerType": "subEvent", "ownerId": "parent:other", "status": "disqualified"},
	}
	want := []dto.MemberOwner{{Kind: "subEvent", ID: "parent:s"}, {Kind: "group", ID: "parent:s:g"}}
	if got := acceptedChildRooms(tree); !slices.Equal(got, want) {
		t.Fatalf("unexpected child memberships: %v", got)
	}
}

func TestManagedMemberJoinsRoomOnlyAfterApproval(t *testing.T) {
	for _, role := range []string{"Member", "Admin"} {
		member := bson.M{"_id": "m", "userId": "guest", "role": "Member", "status": "pending", "requestKind": "invite", "invitedByUserId": "host"}
		host := bson.M{"_id": "h", "userId": "host", "role": role, "status": "accepted"}
		db := testdb.Offline(t, testdb.Rows("activityMembers", member, host), testdb.Written(1))
		q := dto.MembersRequest{Owner: dto.MemberOwner{Kind: "group", ID: "team"}, Action: "accept", TargetUserID: "guest"}
		joined := false
		_, code := ApplyManagedAction(t.Context(), db.DB, bson.M{"userId": "guest"}, q, nil, func(m *ManagedMemberAction) error {
			joined = m.Target == "guest" && m.ID == "team"
			return nil
		})
		if code != 200 || joined != (role == "Admin") {
			t.Fatalf("%s: status %d, joined %t", role, code, joined)
		}
	}
}
