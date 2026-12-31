package service

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	notifications "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/api"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func TestBindParticipant(t *testing.T) {
	fail, w := testdb.Failure(), testdb.Written(1)
	mapping := inviteResult(bson.M{"internalId": "user"})
	for _, tc := range []struct {
		bound any
		reuse bool
		steps []bson.D
		want  int
	}{
		{"other", true, nil, 409}, {"user", true, nil, 200},
		{nil, false, []bson.D{testdb.DuplicateKey(), testdb.Rows(externalIDs)}, 409},
		{nil, false, []bson.D{fail}, 503},
		{nil, false, []bson.D{inviteResult(bson.M{"internalId": "other"})}, 409},
		{nil, false, []bson.D{mapping, fail}, 503},
		{nil, false, []bson.D{mapping, testdb.Written(0)}, 409},
		{nil, false, []bson.D{testdb.DuplicateKey(), testdb.Rows(externalIDs, bson.M{"internalId": "user"}), w}, 200},
		{nil, false, []bson.D{mapping, w}, 200},
	} {
		invite := bson.M{"_id": "link", "claimedUserId": tc.bound, "ownerUserId": "owner", "participantId": "p", "reusable": tc.reuse}
		db := testdb.Offline(t, tc.steps...)
		status := bindParticipant(t.Context(), db.DB, invite, "user")
		if status != tc.want || len(db.Commands) != len(tc.steps) || (invite["claimedUserId"] == "user") != (status == 200) {
			t.Fatal(status, invite)
		}
		if status == 200 && !tc.reuse {
			if db.Commands[0].Lookup("query", "_id").StringValue() != inviteDigest("owner\nparticipant\np") || db.Commands[len(db.Commands)-1].Lookup("updates", "0", "q", "claimedUserId", "$in", "1").StringValue() != "user" {
				t.Fatal(db.Commands)
			}
		}
	}
}

func TestClaimRecord(t *testing.T) {
	first, other := bson.M{"_id": "first"}, bson.M{"_id": "other", "ownerUserId": "u"}
	creator := bson.M{"_id": "creator", "ownerUserId": "u", "creatorUserId": "u"}
	admin := bson.M{"_id": "admin", "ownerUserId": "u", "admins": bson.A{"u"}}
	rows := func(items ...bson.M) bson.D { return testdb.Rows("events", items...) }
	partial := bson.D{{Key: "ok", Value: 1}, {Key: "cursor", Value: bson.M{"id": int64(9), "ns": "test.events", "firstBatch": bson.A{}}}}
	for _, tc := range []struct {
		reuse bool
		steps []bson.D
		id    any
		want  int
	}{
		{false, []bson.D{rows()}, nil, 404}, {false, []bson.D{testdb.Failure()}, nil, 503}, {false, []bson.D{rows(first)}, "first", 200},
		{true, []bson.D{testdb.Failure()}, nil, 503}, {true, []bson.D{partial, testdb.Failure(), testdb.Written(1)}, nil, 503},
		{true, []bson.D{rows(bson.M{"status": "T"})}, nil, 404},
		{true, []bson.D{rows(first, other)}, "first", 200}, {true, []bson.D{rows(first, creator)}, "creator", 200}, {true, []bson.D{rows(other, admin)}, "admin", 200},
	} {
		db := testdb.Offline(t, tc.steps...)
		got, status := claimRecord(t.Context(), db.DB, bson.M{"eventId": "e", "reusable": tc.reuse}, bson.M{"workspaceGroupId": "g"})
		if status != tc.want || got["_id"] != tc.id || tc.reuse && db.Commands[0].Lookup("filter", "workspaceGroupId").StringValue() != "g" {
			t.Fatal(status, got)
		}
	}
	fixture := testdb.Offline(t, rows(first))
	registry := bson.NewRegistry()
	registry.RegisterTypeDecoder(reflect.TypeFor[bson.M](), bson.ValueDecoderFunc(func(bson.DecodeContext, bson.ValueReader, reflect.Value) error { return errors.New("invalid event") }))
	db := fixture.DB.Client().Database("test", options.Database().SetRegistry(registry))
	if _, status := claimRecord(t.Context(), db, bson.M{"reusable": true}, nil); status != 503 {
		t.Fatal(status)
	}
}

func TestEnded(t *testing.T) {
	mingle := bson.M{"mode": "Mingle", "sourceId": "e"}
	for _, tc := range []struct {
		event           bson.M
		steps           []bson.D
		expired, failed bool
	}{
		{bson.M{"expired": true}, nil, true, false}, {bson.M{"endAtIso": "invalid"}, nil, false, true},
		{bson.M{"endAtIso": "2000-01-01T00:00:00Z"}, nil, true, false}, {bson.M{"endAtIso": "2100-01-01T00:00:00Z"}, nil, false, false},
		{mingle, []bson.D{testdb.Rows("activityMingleSessions")}, false, false},
		{mingle, []bson.D{testdb.Rows("activityMingleSessions", bson.M{})}, true, false},
		{mingle, []bson.D{testdb.Failure()}, false, true},
	} {
		got, err := ended(t.Context(), testdb.Offline(t, tc.steps...).DB, tc.event)
		if got != tc.expired || (err != nil) != tc.failed {
			t.Fatal(tc.event, got, err)
		}
	}
}

func claimInvite(kind string, reuse bool, bound any) bson.D {
	return testdb.Rows(participantInvites, bson.M{"_id": "link", "ownerUserId": "owner", "eventId": "g", "ownerType": kind, "reusable": reuse, "claimedUserId": bound})
}
func TestClaimParticipant(t *testing.T) {
	token := strings.Repeat("x", 43)
	u := bson.M{"userId": "user"}
	profile := bson.M{"userId": "profile", "accountUserId": "user"}
	fail, missing := testdb.Failure(), testdb.Rows("users")
	group := claimInvite("community", true, nil)
	single, shared := claimInvite("event", false, nil), claimInvite("event", true, nil)
	bound := claimInvite("event", false, "profile")
	owner := watchOwner()
	active, workspace := testdb.Rows("events", bson.M{}), testdb.Rows("events", bson.M{"workspaceGroupId": "g"})
	for _, tc := range []struct {
		name  string
		user  bson.M
		token string
		steps []bson.D
		want  int
	}{
		{"no actor", nil, token, nil, 401}, {"malformed", u, "short", nil, 404},
		{"missing", u, token, []bson.D{testdb.Rows(participantInvites)}, 404}, {"lookup", u, token, []bson.D{fail}, 503},
		{"owner lookup", u, token, []bson.D{group, fail}, 503}, {"no community owner", u, token, []bson.D{group, missing}, 404},
		{"no shared owner", u, token, []bson.D{shared, missing}, 404},
		{"no admin", u, token, []bson.D{group, owner, testdb.Rows("communityGroups")}, 404},
		{"no account", profile, token, append(append([]bson.D{group, owner}, inviteAdmin()...), missing), 401},
		{"community bound", u, token, append([]bson.D{claimInvite("community", false, "other"), owner}, inviteAdmin()...), 409},
		{"no event", u, token, []bson.D{single, owner, testdb.Rows("events")}, 404},
		{"invalid end", u, token, []bson.D{single, owner, testdb.Rows("events", bson.M{"endAtIso": "bad"})}, 503},
		{"workspace account", profile, token, []bson.D{single, owner, workspace, fail}, 503},
		{"different account", u, token, []bson.D{bound, owner, workspace, missing}, 409},
		{"bound lookup", u, token, []bson.D{bound, owner, workspace, fail}, 503},
		{"missing workspace owner", u, token, []bson.D{single, missing, workspace}, 404},
		{"permission error", u, token, []bson.D{single, owner, active, fail}, 503},
		{"permission denied", u, token, []bson.D{single, missing, active}, 403},
		{"already bound", u, token, []bson.D{claimInvite("event", false, "other"), owner, testdb.Rows("events", bson.M{"expired": true})}, 409},
		{"expired", u, token, []bson.D{shared, owner, testdb.Rows("events", bson.M{"expired": true, "workspaceGroupId": "g"})}, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			got, code := ClaimParticipant(t.Context(), db.DB, tc.user, tc.token, nil)
			if code != tc.want || len(db.Commands) != len(tc.steps) || got.ChangedUser != "" || code == 200 && got.Response["invitationAvailable"] != false {
				t.Fatal(got, code, len(db.Commands))
			}
			if len(db.Commands) > 0 && db.Commands[0].Lookup("filter", "tokenHash").StringValue() != inviteDigest(token) {
				t.Fatal("token lookup")
			}
		})
	}
}

func TestClaimMembership(t *testing.T) {
	token := strings.Repeat("x", 43)
	user := bson.M{"userId": "user"}
	for _, code := range []int{200, 403} {
		claims := membershipClaims{community: func(_ context.Context, _ *mongo.Database, link, owner, actor bson.M, _ notifications.NotificationDelivery) int {
			if link["claimedUserId"] != "user" || owner["userId"] != "owner" || actor["userId"] != "user" {
				t.Fatal(link, owner, actor)
			}
			return code
		}}
		steps := append([]bson.D{claimInvite("community", true, nil), watchOwner()}, inviteAdmin()...)
		db := testdb.Offline(t, steps...)
		got, status := claims.claim(t.Context(), db.DB, user, token, nil)
		if status != code || code == 200 && got.Response["groupId"] != "g" {
			t.Fatal(status, got)
		}
	}
	for _, tc := range []struct {
		workspaceCode, eventCode int
		changed                  bool
		want                     string
	}{
		{403, 0, false, ""}, {200, 409, false, ""}, {200, 200, false, ""}, {200, 200, true, "profile"},
	} {
		claims := membershipClaims{
			workspace: func(_ context.Context, _ *mongo.Database, id string, owner, account bson.M, _ notifications.NotificationDelivery) (bson.M, int) {
				if id != "g" || owner["userId"] != "owner" || account["userId"] != "user" {
					t.Fatal(id, owner, account)
				}
				return bson.M{"userId": "profile"}, tc.workspaceCode
			},
			invite: func(_ context.Context, _ *mongo.Database, invite, event bson.M, actor string) (bool, int) {
				if actor != "profile" || invite["claimedUserId"] != actor || event["workspaceGroupId"] != "g" {
					t.Fatal(invite, event, actor)
				}
				return tc.changed, tc.eventCode
			},
		}
		steps := []bson.D{claimInvite("event", true, "profile"), watchOwner(), testdb.Rows("events", bson.M{"workspaceGroupId": "g"}), testdb.Rows("users", bson.M{"userId": "profile"})}
		if tc.workspaceCode == 200 {
			steps = append(steps, invitePermission()...)
		}
		db := testdb.Offline(t, steps...)
		got, code := claims.claim(t.Context(), db.DB, user, token, nil)
		if code != max(tc.workspaceCode, tc.eventCode) || got.ChangedUser != tc.want || (got.InvitedBy == "owner") != tc.changed || len(db.Commands) != len(steps) {
			t.Fatal(got, code, len(db.Commands))
		}
	}
	claims := membershipClaims{join: func(_ context.Context, _ *mongo.Database, actor bson.M, id string, _ notifications.NotificationDelivery) (bool, int) {
		if actor["userId"] != "user" || id != "g" {
			t.Fatal(actor, id)
		}
		return true, 200
	}}
	db := testdb.Offline(t, claimInvite("event", true, nil), watchOwner(), testdb.Rows("events", bson.M{}), testdb.Rows("activityMembers"), testdb.Rows("events"), testdb.Rows("accessPolicyDefinitions"))
	got, code := claims.claim(t.Context(), db.DB, user, token, nil)
	if code != 200 || got.ChangedUser != "user" || got.InvitedBy != "" || got.Response["invitationAvailable"] != true {
		t.Fatal(code, got)
	}
}
