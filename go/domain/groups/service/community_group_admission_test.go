package service

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	notifications "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/api"
	"go.mongodb.org/mongo-driver/v2/bson"
)

type groupOutbox struct {
	notifications.NotificationDelivery
	intents []notifications.NotificationIntent
	fail    bool
}

func (o *groupOutbox) EnqueueOnce(_ context.Context, key string, intent notifications.NotificationIntent) (*notifications.Receipt, error) {
	if key == "" || o.fail {
		return nil, errors.New("notification failed")
	}
	o.intents = append(o.intents, intent)
	return &notifications.Receipt{}, nil
}

func TestWorkspaceSelection(t *testing.T) {
	if _, code := Workspaces(t.Context(), nil, nil, ""); code != 401 {
		t.Fatal(code)
	}
	g, u, m := groupData()
	db := testdb.Offline(t, memberRows(m, bson.M{"ownerId": "h", "status": "pending"}, bson.M{"ownerId": "i", "status": "blocked"}), groupRows(g, bson.M{"_id": "h"}, bson.M{"_id": "i"}, bson.M{"_id": "unknown"}), userRows())
	result, code := Workspaces(t.Context(), db.DB, u, "work")
	rows := result["workspaces"].([]bson.M)
	if code != 200 || result["trash"] != 1 || len(rows) != 2 || rows[0]["role"] != "Admin" || rows[1]["membershipStatus"] != "pending" {
		t.Fatal(code, rows)
	}
	ids, err := db.Commands[1].Lookup("filter", "_id", "$in").Array().Values()
	if err != nil || len(ids) != 3 || db.Commands[1].Lookup("filter", "groupType").StringValue() != "work" {
		t.Fatal(db.Commands)
	}
}

func TestAdminBaseMembership(t *testing.T) {
	_, actor, m := groupData()
	actor["hostTier"] = "admin"
	const base = "myscoutee-work"
	g := groupRows(bson.M{"_id": base, "groupType": "work", "policy": bson.M{"workspace": true}})
	empty, fail, w, conflict := memberRows(), testdb.Failure(), testdb.Written(1), testdb.DuplicateKey()
	for _, tc := range []struct {
		name          string
		steps         []bson.D
		status, count int
	}{
		{"members", []bson.D{fail}, 503, 0},
		{"groups", []bson.D{empty, fail}, 503, 0},
		{"lookup", []bson.D{empty, g, fail}, 503, 0},
		{"deleted base", []bson.D{empty, groupRows(bson.M{"_id": base, "lifecycleStatus": "deleted"}), userRows()}, 200, 0},
		{"blocked", []bson.D{empty, g, memberRows(bson.M{"status": "blocked"}), userRows()}, 200, 0},
		{"insert", []bson.D{empty, g, empty, fail}, 503, 0},
		{"retry error", []bson.D{empty, g, empty, conflict, fail}, 503, 0},
		{"retry", []bson.D{empty, g, empty, conflict, memberRows(m), userRows()}, 200, 1},
		{"admit", []bson.D{empty, g, empty, w, w, w, fail}, 503, 0},
		{"profiles", []bson.D{empty, g, empty, w, w, w, w, fail}, 503, 0},
		{"success", []bson.D{empty, g, empty, w, w, w, w, userRows()}, 200, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			result, status := Workspaces(t.Context(), db.DB, actor, "")
			got, _ := result["workspaces"].([]bson.M)
			if status != tc.status || len(got) != tc.count || len(db.Commands) != len(tc.steps) {
				t.Fatal(status, got, len(db.Commands))
			}
			if tc.count == 1 && (got[0]["groupId"] != base || got[0]["role"] != "Admin") {
				t.Fatal(got)
			}
		})
	}
}

func TestJoinGroup(t *testing.T) {
	if _, status := Join(t.Context(), nil, nil, "g", nil); status != 401 {
		t.Fatal(status)
	}
	g, u, m := groupData()
	const base = "myscoutee-work"
	space := groupRows(bson.M{"_id": base, "policy": bson.M{"workspace": true}})
	group, accepted, empty, fail, w := groupRows(g), memberRows(m), memberRows(), testdb.Failure(), testdb.Written(1)
	pending := memberRows(bson.M{"_id": "p", "userId": "me", "status": "pending", "requestKind": "join"})
	admins := memberRows(bson.M{"userId": "other"}, bson.M{"userId": "me"}, bson.M{"userId": "other"})
	for _, tc := range []struct {
		name, id string
		steps    []bson.D
		want     int
	}{
		{"missing", "g", []bson.D{groupRows()}, 404},
		{"group error", "g", []bson.D{fail}, 503},
		{"member error", "g", []bson.D{group, fail}, 503},
		{"invitation only", "g", []bson.D{groupRows(bson.M{"visibility": "invitation"}), empty}, 404},
		{"review", "g", []bson.D{groupRows(bson.M{"lifecycleStatus": "under-review"}), accepted}, 403},
		{"moderated", "g", []bson.D{groupRows(bson.M{"moderationStatus": "pending"}), accepted}, 403},
		{"approved", "g", []bson.D{groupRows(bson.M{"moderationStatus": "accepted"}), accepted}, 200},
		{"blocked base", base, []bson.D{space, memberRows(bson.M{"status": "blocked"})}, 403},
		{"joined base", base, []bson.D{space, accepted}, 200},
		{"base conflict", base, []bson.D{space, empty, testdb.DuplicateKey()}, 409},
		{"decrement", base, []bson.D{space, pending, w, w, w, fail}, 503},
		{"admission", base, []bson.D{space, empty, w, w, w, fail}, 503},
		{"promote pending", base, []bson.D{space, pending, w, w, w, w, w}, 200},
		{"invite", "g", []bson.D{group, memberRows(bson.M{"status": "pending", "requestKind": "invite"})}, 200},
		{"join conflict", "g", []bson.D{group, empty, testdb.DuplicateKey()}, 409},
		{"increment", "g", []bson.D{group, empty, w, w, w, fail}, 503},
		{"admins", "g", []bson.D{group, pending, fail}, 503},
		{"notification", "g", []bson.D{group, pending, admins}, 503},
		{"no admins", "g", []bson.D{group, pending, empty}, 200},
		{"request", "g", []bson.D{group, empty, w, w, w, w, admins}, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			steps := tc.steps
			if tc.want == 200 {
				detail := detailReplies()
				detail[1] = groupRows(bson.M{"_id": tc.id, "ownerUserId": "me"})
				steps = append(append(steps, userRows(u)), detail...)
			}
			db := testdb.Offline(t, steps...)
			out := &groupOutbox{fail: tc.name == "notification"}
			got, code := Join(t.Context(), db.DB, u, tc.id, out)
			if code != tc.want || len(db.Commands) != len(steps) || code == 200 && got["id"] != tc.id {
				t.Fatal(code, got, len(db.Commands))
			}
			if tc.name == "request" {
				if len(out.intents) != 1 || out.intents[0].Type != "community-join-requested" || !slices.Equal(out.intents[0].RecipientUserIDs, []string{"other"}) || db.Commands[2].Lookup("documents", "0", "pendingSource").StringValue() != "member" {
					t.Fatal(out.intents)
				}
			} else if len(out.intents) != 0 {
				t.Fatal(out.intents)
			}
		})
	}
}
