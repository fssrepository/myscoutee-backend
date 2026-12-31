package service

import (
	"errors"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestManagedRuntimeAccess(t *testing.T) {
	ctx := t.Context()
	none, fail, creator := eventRows(), testdb.Failure(), eventRows(bson.M{"creatorUserId": "u"})
	for _, tc := range []struct {
		slot  bson.M
		steps []bson.D
		want  bool
	}{
		{nil, []bson.D{none, creator}, true}, {bson.M{"parentEventId": "other"}, nil, false}, {bson.M{"parentEventId": "e", "workspaceGroupId": "different"}, nil, false},
		{bson.M{"parentEventId": "e"}, []bson.D{creator}, true},
	} {
		db := testdb.Offline(t, tc.steps...)
		if ok, err := canManageRuntime(ctx, db.DB, "e:slot:x", "u", "", tc.slot); err != nil || ok != tc.want {
			t.Fatal(tc, ok, err)
		}
	}
	if _, err := canManageRuntime(ctx, testdb.Offline(t, fail).DB, "e:slot:x", "u", "", nil); err == nil {
		t.Fatal("slot lookup")
	}
	m := ManagedMemberAction{Manager: true, Kind: "subEvent", ID: "e:s", Runtime: "e", Stage: "s"}
	if yes, err := m.manages(ctx, nil, "", nil); yes || err != nil {
		t.Fatal(yes, err)
	}
	stage := func(status string) bson.D {
		return eventRows(scheduledEvent(bson.M{"id": "s", "stageStatus": status, "tournamentLeaderboardType": "Score"}))
	}
	for _, tc := range []struct {
		kind, id, stage string
		row             bson.D
		want            bool
	}{
		{"subEvent", "e:s", "s", none, false}, {"subEvent", "e:s", " s ", stage("RS"), false}, {"subEvent", "e:s", "s", stage("A"), false}, {"subEvent", "e:s", "s", stage("RS"), true},
		{"group", "e:s:g", "s", eventRows(scheduledEvent(bson.M{"id": "s", "groups": bson.A{bson.M{"id": "bad"}, bson.M{"id": "g"}}})), true},
		{"group", "e:s:g", "s", eventRows(scheduledEvent(bson.M{"id": "s"})), false},
	} {
		m.Kind, m.ID, m.Stage = tc.kind, tc.id, tc.stage
		if ok, err := m.allowsOrganizer(ctx, testdb.Offline(t, tc.row).DB); err != nil || ok != tc.want {
			t.Fatal(tc, ok, err)
		}
	}
	m.Runtime = ""
	if ok, _ := m.allowsOrganizer(ctx, nil); ok {
		t.Fatal("missing runtime")
	}
}
func TestManagedPatches(t *testing.T) {
	member := bson.M{"role": "Member", "status": "accepted"}
	invite := bson.M{"status": "pending", "requestKind": "invite", "invitedByUserId": "friend"}
	pending := bson.M{"status": "pending", "requestKind": "join"}
	dq := bson.M{"status": "disqualified"}
	admin := bson.M{"role": "Admin", "status": "accepted"}
	for _, tc := range []struct {
		action, actor   string
		manager, scoped bool
		current         bson.M
		want            string
	}{
		{"set-organizer-only", "other", true, false, member, ""}, {"set-organizer-only", "u", true, false, dq, ""}, {"set-organizer-only", "u", false, false, pending, ""},
		{"set-organizer-only", "u", false, true, pending, "organizer-only"}, {"set-participant", "u", true, false, member, "participant"},
		{"accept", "other", true, false, invite, ""}, {"remove", "u", false, false, invite, "removed"}, {"remove", "admin", true, false, invite, "removed"},
		{"remove", "friend", false, false, invite, "removed"}, {"remove", "other", false, false, invite, ""}, {"disqualify", "u", true, false, invite, ""},
		{"accept", "admin", true, false, pending, "accepted"}, {"accept", "admin", true, false, member, ""},
		{"remove", "u", false, false, pending, "removed"}, {"disqualify", "admin", true, false, member, "disqualified"}, {"disqualify", "admin", true, false, dq, ""},
		{"reinstate", "admin", true, false, dq, "reinstated"}, {"reinstate", "admin", true, false, member, ""},
		{"promote-admin", "admin", true, false, member, "admin-promoted"}, {"promote-admin", "admin", true, false, dq, ""}, {"promote-admin", "admin", true, false, admin, ""},
		{"step-down-admin", "admin", true, false, dq, ""}, {"step-down-admin", "admin", true, false, member, ""},
	} {
		m := ManagedMemberAction{Action: tc.action, Actor: tc.actor, Target: "u", Manager: tc.manager, Scoped: tc.scoped, Current: tc.current}
		patch, k := m.patch("now")
		if tc.want == "" {
			if patch != nil || k != "" {
				t.Fatal(tc, patch, k)
			}
		} else if patch == nil || k != "event.member."+tc.want {
			t.Fatal(tc, patch, k)
		}
	}
}
func managedRequest(kind, id, action, target string) dto.MembersRequest {
	return dto.MembersRequest{Owner: dto.MemberOwner{Kind: kind, ID: id}, Action: action, TargetUserID: target}
}
func TestApplyManagedRoomAction(t *testing.T) {
	ctx := t.Context()
	none, fail, ok := eventRows(), testdb.Failure(), testdb.Written(1)
	admin := bson.M{"userId": "u", "role": "Admin", "status": "accepted"}
	member := bson.M{"userId": "v", "role": "Member", "status": "accepted"}
	removed := bson.M{"userId": "v", "status": "deleted", "updatedUser": "u"}
	invite := bson.M{"userId": "u", "status": "pending", "requestKind": "invite", "invitedByUserId": "peer"}
	user := bson.M{"userId": "u"}
	group := managedRequest("group", "e:s:g", "remove", "v")
	scoped := group
	scoped.EventID = "e"
	scoped.SubEventID = "s"
	missingStage := scoped
	missingStage.SubEventID = ""
	sub := managedRequest("subEvent", "e:s", "remove", "v")
	organizer := managedRequest("subEvent", "e:s", "set-organizer-only", "u")
	organizer.SubEventID = "s"
	join := managedRequest("subEvent", "e:s", "accept", "u")
	creator := eventRows(bson.M{"creatorUserId": "u"})
	for _, q := range []dto.MembersRequest{{}, managedRequest("group", "g", "remove", ""), managedRequest("group", "g", "", "v")} {
		if key, code := ApplyManagedAction(ctx, nil, user, q, nil, nil); code != 200 || key != "" {
			t.Fatal(q, key, code)
		}
	}
	if _, code := ApplyManagedAction(ctx, nil, nil, group, nil, nil); code != 200 {
		t.Fatal(code)
	}
	for _, tc := range []struct {
		name   string
		q      dto.MembersRequest
		steps  []bson.D
		key    string
		status int
	}{
		{"lookup", group, []bson.D{fail}, "", 503}, {"missing", group, []bson.D{none}, "", 200},
		{"duplicate", group, []bson.D{eventRows(admin, member, member), ok}, "event.member.removed", 200},
		{"retry", group, []bson.D{eventRows(removed)}, "", 503}, {"replayed", group, []bson.D{eventRows(removed)}, "", 200},
		{"foreign", group, []bson.D{eventRows(bson.M{"userId": "v", "status": "deleted"})}, "", 200},
		{"deleted", join, []bson.D{eventRows(bson.M{"userId": "u", "status": "deleted"})}, "", 200},
		{"manage", sub, []bson.D{eventRows(member), fail}, "", 503}, {"denied", sub, []bson.D{eventRows(member), none, none}, "", 200},
		{"organizer", organizer, []bson.D{eventRows(admin), fail}, "", 503}, {"restricted", organizer, []bson.D{mingleMembers("u"), none, none}, "", 200},
		{"organizer write", organizer, []bson.D{eventRows(admin), eventRows(scheduledEvent(bson.M{"id": "s"})), ok, none, ok, none}, "event.member.organizer-only", 200},
		{"inviter", join, []bson.D{eventRows(invite), creator, fail}, "", 503}, {"not pending", join, []bson.D{eventRows(admin)}, "", 200},
		{"approval", join, []bson.D{eventRows(bson.M{"userId": "u", "status": "pending", "requestKind": "join"}), none, none}, "", 200},
		{"step down", managedRequest("group", "g", "step-down-admin", "u"), []bson.D{eventRows(admin, bson.M{"userId": "a", "status": "pending"}, member, bson.M{"userId": "b", "role": "Manager", "status": "accepted"}), ok}, "event.member.admin-stepped-down", 200},
		{"write", group, []bson.D{eventRows(admin, member), fail}, "", 503},
		{"counter", scoped, []bson.D{eventRows(admin, member), ok, fail}, "", 503}, {"without stage", missingStage, []bson.D{eventRows(admin, member), ok}, "event.member.removed", 200},
		{"chat", sub, []bson.D{eventRows(admin, member), ok, none, testdb.Written(0)}, "", 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			key, status := ApplyManagedAction(ctx, db.DB, user, tc.q, nil, func(*ManagedMemberAction) error {
				if tc.name == "retry" || tc.name == "chat" {
					return errors.New("room")
				}
				return nil
			})
			if status != tc.status || key != tc.key || len(db.Commands) != len(tc.steps) {
				t.Fatal(status, key, len(db.Commands), len(tc.steps))
			}
		})
	}
}
func TestApplyManagedAssetAction(t *testing.T) {
	none, fail, ok := eventRows(), testdb.Failure(), testdb.Written(1)
	user := bson.M{"userId": "u"}
	manager := eventRows(resourceFixture())
	member := mingleMembers("v")
	request := func(id, status string) bson.M {
		return bson.M{"id": id, "userId": "v", "status": status, "booking": bson.M{"eventId": "e", "subEventId": "s"}}
	}
	asset := eventRows(bson.M{"ownerUserId": "u", "requests": bson.A{nil, bson.M{}, request("old", "deleted"), request("a", "accepted"), request("b", "accepted")}})
	general := managedRequest("asset", "car", "remove", "v")
	scoped := general
	scoped.EventID = "e"
	scoped.SubEventID = "s"
	a := scoped
	a.AssetRequestID = "a"
	b := scoped
	b.TargetMemberID = "b"
	org := scoped
	org.Action = "set-participant"
	org.TargetUserID = "u"
	disqualify := scoped
	disqualify.Action = "disqualify"
	join := managedRequest("asset", "car", "accept", "u")
	join.EventID = "e"
	for _, tc := range []struct {
		name   string
		q      dto.MembersRequest
		steps  []bson.D
		key    string
		status int
	}{
		{"asset", general, []bson.D{member, fail}, "", 503}, {"absent", general, []bson.D{member, none}, "", 200},
		{"scope", scoped, []bson.D{none, asset, fail}, "", 503}, {"save", general, []bson.D{member, asset, ok}, "", 409},
		{"general", general, []bson.D{member, asset, ok}, "event.member.removed", 200},
		{"self", join, []bson.D{mingleMembers("u"), asset}, "", 200},
		{"request", a, []bson.D{member, asset, manager, ok}, "event.member.removed", 200},
		{"member", b, []bson.D{none, asset, manager}, "event.member.removed", 200},
		{"booking", scoped, []bson.D{none, asset, manager}, "", 409},
		{"disqualify", disqualify, []bson.D{none, asset, manager}, "event.member.disqualified", 200},
		{"new organizer", org, []bson.D{none, asset, manager, ok, none, none, none, none}, "event.member.participant", 200},
		{"stored organizer", org, []bson.D{mingleMembers("u"), asset, manager, ok, fail}, "", 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			key, status := ApplyManagedAction(t.Context(), db.DB, user, tc.q, func(m *ManagedMemberAction, next bson.M) int {
				if tc.name == "save" || tc.name == "booking" {
					return 409
				}
				if tc.name == "request" && next["syncKey"] != "a" || tc.name == "member" && next["syncKey"] != "b" {
					t.Fatal(next)
				}
				return 200
			}, nil)
			if status != tc.status || key != tc.key || len(db.Commands) != len(tc.steps) {
				t.Fatal(status, key, len(db.Commands), len(tc.steps))
			}
		})
	}
}

func TestManagedAcceptanceAndOrganizerScope(t *testing.T) {
	none, ok := eventRows(), testdb.Written(1)
	admin := bson.M{"userId": "u", "role": "Admin", "status": "accepted"}
	request := bson.M{"userId": "v", "status": "pending", "requestKind": "join"}
	own := managedRequest("asset", "car", "accept", "u")
	own.EventID = "e"
	own.SubEventID = "s"
	invite := eventRows(bson.M{"ownerUserId": "v", "requests": bson.A{bson.M{"userId": "u", "status": "pending", "booking": bson.M{"eventId": "e", "subEventId": "s"}}}})
	for _, tc := range []struct {
		q     dto.MembersRequest
		steps []bson.D
		key   string
	}{
		{managedRequest("group", "g", "accept", "v"), []bson.D{eventRows(admin, request), ok}, "event.member.accepted"},
		{managedRequest("asset", "car", "set-organizer-only", "u"), []bson.D{eventRows(admin), eventRows(bson.M{"ownerUserId": "u"}), ok}, "event.member.organizer-only"},
		{own, []bson.D{none, invite, none, none, none}, "event.member.accepted"},
	} {
		db := testdb.Offline(t, tc.steps...)
		key, status := ApplyManagedAction(t.Context(), db.DB, bson.M{"userId": "u"}, tc.q, func(m *ManagedMemberAction, patch bson.M) int {
			if !m.Scoped || patch["status"] != "accepted" {
				t.Fatal(m, patch)
			}
			return 200
		}, func(*ManagedMemberAction) error { return nil })
		if status != 200 || key != tc.key || len(db.Commands) != len(tc.steps) {
			t.Fatal(tc.q, status, key, len(db.Commands))
		}
	}
}
