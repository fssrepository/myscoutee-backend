package service

import (
	"maps"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func workspaceReplies(id, kind string) []bson.D {
	group := groupRows(bson.M{"_id": id, "groupType": kind, "policy": bson.M{"workspace": true}})
	member := memberRows(bson.M{"userId": "u", "status": "accepted"})
	return []bson.D{group, member, userRows(bson.M{"userId": "profile"}), testdb.Written(1), group, member}
}

func TestActivateAndJoinBase(t *testing.T) {
	u := bson.M{"userId": "u"}
	steps := workspaceReplies("g", "work")
	for _, tc := range []struct {
		id    string
		steps []bson.D
		want  int
	}{
		{"g", []bson.D{groupRows()}, 404},
		{"g", append(steps[:3:3], testdb.Failure()), 503},
		{"g", append(steps[:4:4], groupRows()), 404},
		{"g", append(steps[:5:5], memberRows()), 403},
		{"g", append(steps, groupRows()), 404},
		{"g", workspaceReplies("g", "dating"), 200},
		{"myscoutee-work", workspaceReplies("myscoutee-work", "work"), 200},
		{"g", append(append(steps, groupRows(bson.M{"_id": "myscoutee-work"}), steps[1], userRows(u)), detailReplies()...), 200},
	} {
		db := testdb.Offline(t, tc.steps...)
		got, code := activateAndJoinBase(t.Context(), db.DB, u, tc.id, nil)
		if code != tc.want || len(db.Commands) != len(tc.steps) || code == 200 && got["userId"] != "profile" {
			t.Fatal(code, len(db.Commands), got)
		}
		if len(tc.steps) > 6 && db.Commands[6].Lookup("filter", "_id").StringValue() != "myscoutee-work" {
			t.Fatal(db.Commands)
		}
	}
}

func acceptReplies() []bson.D {
	g, _, m := groupData()
	w := testdb.Written(1)
	invite := newMember(g, "u", "Member", "pending", "invite", "me")
	return append([]bson.D{groupRows(g), memberRows(invite), memberRows(invite), w, w, w, memberRows(m), w, groupRows(g)}, actionReplies()...)
}

func TestClaimIntegrationInvite(t *testing.T) {
	_, owner, _ := groupData()
	user := bson.M{"userId": "u"}
	invite := bson.M{"ownerType": "community", "eventId": "g", "claimedUserId": "u"}
	for _, tc := range []struct{ invite, user bson.M }{{nil, user}, {invite, owner}, {invite, bson.M{"userId": "u", "workspaceGroupId": "g"}}} {
		if code := ClaimIntegrationInvite(t.Context(), nil, tc.invite, owner, tc.user, nil); code != 403 {
			t.Fatal(code)
		}
	}
	if code := ClaimIntegrationInvite(t.Context(), testdb.Offline(t, groupRows()).DB, invite, owner, user, nil); code != 404 {
		t.Fatal(code)
	}
	pending := memberRows(bson.M{"status": "pending", "requestKind": "invite"})
	for _, tc := range []struct {
		steps []bson.D
		want  int
	}{
		{[]bson.D{testdb.Failure()}, 503},
		{[]bson.D{memberRows()}, 409},
		{[]bson.D{memberRows(bson.M{"status": "pending", "requestKind": "join"}), groupRows()}, 404},
		{append([]bson.D{memberRows(bson.M{"status": "accepted"})}, workspaceReplies("g", "dating")...), 200},
		{append(append([]bson.D{pending}, acceptReplies()...), workspaceReplies("g", "dating")...), 200},
	} {
		steps := append(inviteReplies(), tc.steps...)
		db := testdb.Offline(t, steps...)
		code := ClaimIntegrationInvite(t.Context(), db.DB, invite, owner, user, &groupOutbox{})
		if code != tc.want || len(db.Commands) != len(steps) {
			t.Fatal(code, len(db.Commands))
		}
		if len(tc.steps) > 7 && db.Commands[len(inviteReplies())+3].Lookup("filter", "userId").StringValue() != "u" {
			t.Fatal("invite must be accepted by recipient")
		}
	}
}

func TestClaimEventInvite(t *testing.T) {
	g, u, m := groupData()
	g["policy"] = bson.M{"workspace": true}
	inviter := bson.M{"workspaceGroupId": "g", "accountUserId": "me"}
	recipient := bson.M{"userId": "u"}
	for _, tc := range []struct{ inviter, recipient, override bson.M }{
		{u, recipient, nil}, {bson.M{"workspaceGroupId": "g"}, recipient, nil}, {inviter, inviter, nil},
		{inviter, recipient, bson.M{"lifecycleStatus": "deleted"}},
		{inviter, recipient, bson.M{"lifecycleStatus": "under-review"}},
		{inviter, recipient, bson.M{"moderationStatus": "pending"}},
		{inviter, recipient, bson.M{"policy": nil}},
	} {
		row := maps.Clone(g)
		maps.Copy(row, tc.override)
		if _, code := ClaimEventInvite(t.Context(), testdb.Offline(t, groupRows(row)).DB, "g", tc.inviter, tc.recipient, nil); code != 403 {
			t.Fatal(tc, code)
		}
	}
	group, host, empty, fail, w := groupRows(g), memberRows(m), memberRows(), testdb.Failure(), testdb.Written(1)
	g["moderationStatus"] = "accepted"
	pending := memberRows(bson.M{"userId": "u", "status": "pending"})
	for _, tc := range []struct {
		steps []bson.D
		want  int
	}{
		{[]bson.D{groupRows()}, 404},
		{[]bson.D{group, fail}, 503},
		{[]bson.D{group, empty}, 403},
		{[]bson.D{group, host, fail}, 503},
		{[]bson.D{group, host, memberRows(bson.M{"status": "blocked"})}, 403},
		{[]bson.D{group, host, memberRows(bson.M{"status": "pending", "communityAction": "restore"})}, 403},
		{[]bson.D{group, host, empty, testdb.DuplicateKey()}, 409},
		{[]bson.D{group, host, empty, w, w, w, fail}, 503},
		{[]bson.D{group, host, pending, w, w, w, groupRows()}, 404},
		{append([]bson.D{group, host, memberRows(bson.M{"status": "accepted"})}, workspaceReplies("g", "dating")...), 200},
		{append(append([]bson.D{groupRows(g), host, empty, w, w, w, w}, acceptReplies()...), workspaceReplies("g", "dating")...), 200},
	} {
		db := testdb.Offline(t, tc.steps...)
		got, code := ClaimEventInvite(t.Context(), db.DB, "g", inviter, recipient, &groupOutbox{})
		if code != tc.want || len(db.Commands) != len(tc.steps) || code == 200 && got["userId"] != "profile" {
			t.Fatal(code, len(db.Commands), got)
		}
	}
}
