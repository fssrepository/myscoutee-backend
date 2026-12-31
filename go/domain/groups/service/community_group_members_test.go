package service

import (
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/groups/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestGroupRosterHidesBothBlockDirections(t *testing.T) {
	admin := bson.M{"userId": "admin", "status": "accepted", "role": "Admin"}
	db := testdb.Offline(t, testdb.Rows("communityGroups", bson.M{"_id": "group"}), testdb.Rows("activityMembers", admin),
		testdb.Rows("activityMembers", admin, bson.M{"userId": "in", "status": "accepted"}, bson.M{"userId": "out", "status": "accepted"}, bson.M{"userId": "other", "status": "accepted"}),
		testdb.Rows("users", bson.M{"userId": "admin"}, bson.M{"userId": "in", "blockedUserIds": bson.A{"admin"}}, bson.M{"userId": "out"}, bson.M{"userId": "other"}))
	rows, code := Roster(t.Context(), db.DB, bson.M{"userId": "admin", "blockedUserIds": bson.A{"out"}}, "group", false)
	if code != 200 || len(rows) != 2 || rows[0]["userId"] != "admin" || rows[1]["userId"] != "other" {
		t.Fatal(code, rows)
	}
}

func TestGroupOrderUsesDistanceOnlyWhenRequested(t *testing.T) {
	user := func(id string, lat float64) bson.M {
		return bson.M{"userId": id, "locationCoordinates": bson.M{"latitude": lat, "longitude": 15.0}}
	}
	for sort, first := range map[string]string{"updated": "a", "distance": "b"} {
		db := testdb.Offline(t, testdb.Rows("communityGroups", bson.M{"_id": "a", "ownerUserId": "far", "updatedAtIso": "2026-03-02"}, bson.M{"_id": "b", "ownerUserId": "near", "updatedAtIso": "2026-03-01"}), testdb.Rows("users", user("far", 49), user("near", 48.01)))
		rows, code := ordered(t.Context(), db.DB, user("me", 48), nil, dto.Query{Bucket: "explore", Sort: sort}, "")
		if code != 200 || len(rows) != 2 || rows[0].id != first {
			t.Fatal(sort, code, rows)
		}
	}
}

func TestGroupRosterVisibility(t *testing.T) {
	g, u, m := groupData()
	me := bson.M{"userId": "me", "status": "accepted"}
	pending := bson.M{"userId": "pending", "status": "pending"}
	admin := bson.M{"userId": "admin", "status": "accepted", "role": "Admin"}
	other := bson.M{"userId": "other", "status": "accepted"}
	rows := memberRows(pending, me, admin, other, bson.M{"userId": "missing", "status": "accepted"})
	users := userRows(pending, me, admin, other)
	hidden := groupRows(bson.M{"_id": "g", "hideMembers": true})
	for _, tc := range []struct {
		name    string
		steps   []bson.D
		pending bool
		code    int
		ids     []string
	}{
		{"missing", []bson.D{groupRows()}, false, 404, nil},
		{"members failure", []bson.D{groupRows(g), memberRows(m), testdb.Failure()}, false, 503, nil},
		{"users failure", []bson.D{groupRows(g), memberRows(m), rows, testdb.Failure()}, false, 503, nil},
		{"admin pending", []bson.D{hidden, memberRows(m), rows, users}, true, 200, []string{"pending"}},
		{"pending hidden", []bson.D{hidden, memberRows(me), rows}, true, 200, nil},
		{"hidden", []bson.D{hidden, memberRows(me), rows, users}, false, 200, []string{"me", "admin"}},
		{"open", []bson.D{groupRows(g), memberRows(me), rows, users}, false, 200, []string{"me", "admin", "other"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			got, code := Roster(t.Context(), db.DB, u, "g", tc.pending)
			if code != tc.code || len(got) != len(tc.ids) || len(db.Commands) != len(tc.steps) {
				t.Fatal(code, got, len(db.Commands))
			}
			for i, id := range tc.ids {
				if got[i]["userId"] != id {
					t.Fatal(got)
				}
			}
		})
	}
	if _, code := MemberSummary(t.Context(), testdb.Offline(t, testdb.Failure()).DB, u, "g"); code != 503 {
		t.Fatal(code)
	}
	if _, code := MemberSummary(t.Context(), testdb.Offline(t, append(detailReplies(), groupRows())...).DB, u, "g"); code != 404 {
		t.Fatal(code)
	}
	db := testdb.Offline(t, append(detailReplies(), groupRows(g), memberRows(m), rows, users)...)
	got, code := MemberSummary(t.Context(), db.DB, u, "g")
	if code != 200 || got["capacityTotal"] != 2 || len(got["acceptedMemberUserIds"].([]string)) != 3 || got["pendingMemberUserIds"].([]string)[0] != "pending" {
		t.Fatal(code, got)
	}
}

func TestRequireAdmin(t *testing.T) {
	g, u, m := groupData()
	for _, tc := range []struct {
		steps  []bson.D
		status int
	}{
		{[]bson.D{groupRows()}, 404},
		{[]bson.D{groupRows(g), testdb.Failure()}, 503},
		{[]bson.D{groupRows(g), memberRows()}, 403},
		{[]bson.D{groupRows(bson.M{"lifecycleStatus": "deleted"}), memberRows(m)}, 403},
		{[]bson.D{groupRows(bson.M{"lifecycleStatus": "under-review"}), memberRows(m)}, 403},
		{[]bson.D{groupRows(g), memberRows(m)}, 200},
	} {
		if status := RequireAdmin(t.Context(), testdb.Offline(t, tc.steps...).DB, u, "g"); status != tc.status {
			t.Fatal(tc, status)
		}
	}

}

func inviteReplies() []bson.D {
	g, _, m := groupData()
	return append([]bson.D{groupRows(g), memberRows(m), userRows(), memberRows(), memberRows(), groupRows(g), memberRows(m), memberRows()}, detailReplies()...)
}

func TestInviteValidation(t *testing.T) {
	g, u, m := groupData()
	group, admin, fail := groupRows(g), memberRows(m), testdb.Failure()
	for _, tc := range []struct {
		ids   []string
		steps []bson.D
		code  int
	}{
		{nil, []bson.D{groupRows()}, 404},
		{nil, []bson.D{group, memberRows()}, 403},
		{nil, []bson.D{groupRows(bson.M{"lifecycleStatus": "under-review"}), admin}, 403},
		{nil, []bson.D{group, admin}, 400},
		{make([]string, 201), []bson.D{group, admin}, 400},
		{[]string{}, []bson.D{group, admin, fail}, 503},
		{[]string{}, []bson.D{group, admin, userRows(), fail}, 503},
		{[]string{"u"}, []bson.D{group, admin, userRows(bson.M{"userId": "u"}), memberRows(), testdb.DuplicateKey()}, 409},
		{[]string{"u"}, []bson.D{group, admin, userRows(bson.M{"userId": "u"}), memberRows(), testdb.Written(1), testdb.Written(1), testdb.Written(1), fail}, 503},
	} {
		db := testdb.Offline(t, tc.steps...)
		if _, code := Invite(t.Context(), db.DB, u, "g", tc.ids, nil); code != tc.code || len(db.Commands) != len(tc.steps) {
			t.Fatal(code, len(db.Commands), tc.code)
		}
	}
	for _, i := range []int{4, 5, 8} {
		steps := inviteReplies()
		steps[i] = fail
		db := testdb.Offline(t, steps...)
		if _, code := Invite(t.Context(), db.DB, u, "g", []string{}, nil); code != 503 || len(db.Commands) != i+1 {
			t.Fatal(code, len(db.Commands))
		}
	}
}

func TestInviteRecipients(t *testing.T) {
	g, u, m := groupData()
	users := userRows(bson.M{"userId": "a"}, bson.M{"userId": "b"}, bson.M{"userId": "c"}, bson.M{"userId": "blocked", "blockedUserIds": bson.A{"me"}})
	previous := memberRows(bson.M{"userId": "a", "status": "accepted"}, bson.M{"userId": "b", "status": "pending"}, bson.M{"userId": "c", "status": "deleted"})
	active := memberRows(m, newMember(g, "c", "Member", "pending", "invite", "me"), newMember(g, "b", "Member", "pending", "invite", "other"), newMember(g, "d", "Member", "pending", "invite", "me"))
	w := testdb.Written(1)
	for _, fail := range []bool{false, true} {
		steps := append([]bson.D{groupRows(g), memberRows(m), users, previous, w, w, w, w, active}, inviteReplies()[5:]...)
		db := testdb.Offline(t, steps...)
		out := &groupOutbox{fail: fail}
		got, status := Invite(t.Context(), db.DB, u, "g", []string{"a", "b", "c", "c", "blocked"}, out)
		if fail {
			if status != 503 || len(db.Commands) != 9 {
				t.Fatal(status, len(db.Commands))
			}
			continue
		}
		if status != 200 || len(out.intents) != 1 || out.intents[0].RecipientUserIDs[0] != "c" || out.intents[0].Type != "community-invite" {
			t.Fatal(status, got, out.intents)
		}
		if ids := got["invitedUserIds"].([]string); len(ids) != 1 || ids[0] != "c" {
			t.Fatal(ids)
		}
		if db.Commands[4].Lookup("updates", "0", "u", "pendingSource").StringValue() != "admin" || db.Commands[7].Lookup("updates", "0", "u", "$inc", "pendingMembers").AsInt64() != 1 {
			t.Fatal(db.Commands)
		}
	}
}
