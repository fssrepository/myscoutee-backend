package service

import (
	"errors"
	"slices"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func memberPolicy(fact string) bson.D {
	return eventRows(bson.M{"resourceType": "event", "permission": "manage", "required": bson.A{fact}})
}

func TestTournamentMemberRemoval(t *testing.T) {
	fail, ok, none := testdb.Failure(), testdb.Written(1), eventRows()
	rooms, affected := eventDistinct("a", "b"), eventDistinct("a")
	members := eventRows(bson.M{"userId": "admin", "role": "Admin", "organizerOnly": true}, bson.M{"userId": "guest", "role": "Member"})
	for _, tc := range []struct {
		name  string
		steps []bson.D
		fail  bool
		size  int
	}{
		{"rooms", []bson.D{fail}, true, 0}, {"members", []bson.D{rooms, fail}, true, 0}, {"none", []bson.D{rooms, eventDistinct()}, false, 0},
		{"write", []bson.D{rooms, affected, fail}, true, 0}, {"snapshot", []bson.D{rooms, affected, ok, fail}, true, 0},
		{"save", []bson.D{rooms, affected, ok, none, members, fail}, true, 0}, {"event", []bson.D{rooms, affected, ok, none, members, ok, fail}, true, 0},
		{"gone", []bson.D{rooms, affected, ok, none, members, ok, none}, false, 0},
		{"remaining", []bson.D{rooms, affected, ok, none, members, ok, eventRows(bson.M{"sourceId": "a"})}, false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			result, err := removeTournamentParticipation(t.Context(), db.DB, "e", "target", "actor", "then")
			if (err != nil) != tc.fail || len(db.Commands) != len(tc.steps) || len(result) != tc.size {
				t.Fatal(result, err, len(db.Commands))
			}
			if len(result) > 0 && !slices.Equal(result[0].Accepted, []string{"guest", "admin"}) {
				t.Fatal(result)
			}
		})
	}
}

func TestRemoveManagedEventMember(t *testing.T) {
	ctx := t.Context()
	for _, tc := range []struct{ id, actor, target string }{{"", "u", "v"}, {"e", "", "v"}, {"e", "u", ""}, {"e", "u", "u"}} {
		if r, status := RemoveManagedEventMember(ctx, nil, bson.M{"userId": tc.actor}, tc.id, tc.target, nil, nil, nil); r != nil || status != 400 {
			t.Fatal(r, status)
		}
	}
	fail, none, ok, miss := testdb.Failure(), eventRows(), testdb.Written(1), testdb.Written(0)
	e := eventRows(bson.M{"sourceId": "e", "creatorUserId": "u"})
	other := eventRows(bson.M{"sourceId": "e", "creatorUserId": "other"})
	admin := eventRows(bson.M{"status": "accepted", "role": "Admin"})
	invited := eventRows(bson.M{"status": "pending", "requestKind": "invite", "invitedByUserId": "u"})
	pending := eventRows(bson.M{"status": "pending", "requestKind": "join"})
	policy := memberPolicy("actorCanManageMembers")
	action := func(row bson.D, steps ...bson.D) []bson.D { return append([]bson.D{e, row, e, policy, none}, steps...) }
	invite := func(steps ...bson.D) []bson.D { return append([]bson.D{other, invited, none, none}, steps...) }
	accepted := func(steps ...bson.D) []bson.D { return append([]bson.D{e, admin, e, ok}, steps...) }
	members := eventRows(bson.M{"userId": "host", "role": "Admin", "organizerOnly": true}, bson.M{"userId": "guest", "role": "Member"}, bson.M{"userId": "request", "role": "Member", "status": "pending"})
	complete := accepted(none, eventDistinct(), none, none, ok, none, none, none, members, members)
	for _, tc := range []struct {
		name    string
		steps   []bson.D
		status  int
		applied bool
	}{
		{"event", []bson.D{fail}, 503, false}, {"absent", []bson.D{none}, 403, false}, {"workspace", []bson.D{eventRows(bson.M{"workspaceGroupId": "different"})}, 403, false},
		{"lookup", []bson.D{e, fail}, 503, false}, {"policy", []bson.D{e, pending, fail}, 503, false},
		{"denied", []bson.D{other, admin, none, none, policy, none}, 403, false},
		{"missing", action(none), 200, false}, {"deleted", action(eventRows(bson.M{"status": "deleted"})), 200, false},
		{"other inviter", action(eventRows(bson.M{"status": "pending", "requestKind": "invite"})), 200, false},
		{"access", []bson.D{e, admin, fail}, 503, false}, {"manager", invite(fail), 503, false},
		{"ownership changed", []bson.D{e, admin, none, none, fail}, 503, false},
		{"access changed", action(pending, none, none, fail), 503, false},
		{"queue", invite(admin), 503, false}, {"write", invite(none, fail), 503, false}, {"conflict", invite(none, miss), 409, false},
		{"profile", accepted(fail), 503, false}, {"tournament", accepted(none, fail), 503, false},
		{"cleanup", accepted(none, eventDistinct()), 503, false}, {"waitlist", accepted(none, eventDistinct(), fail), 503, false},
		{"request", invite(none, ok, none, none, ok, none, fail), 503, false},
		{"inbox", invite(none, ok, none, none, ok, none, ok, fail), 503, false},
		{"invited", invite(none, ok, none, none, ok, none, ok, miss), 200, true},
		{"pending", action(pending, e, ok, none, none, ok, none), 200, true},
		{"reconcile", accepted(none, eventDistinct(), none, none, ok, none, fail), 503, false},
		{"snapshot", accepted(none, eventDistinct(), none, none, ok, none, none, fail), 503, false},
		{"audience", accepted(none, eventDistinct(), none, none, ok, none, none, none, none, fail), 503, false},
		{"notify", complete, 503, false}, {"accepted", complete, 200, true},
		{"disqualified", action(eventRows(bson.M{"status": "disqualified"}), e, ok, none, none, ok, none, none, none, none, none), 200, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			d := &eventDelivery{fail: tc.name == "notify"}
			queued := false
			queue := func() error {
				queued = true
				if tc.name == "queue" {
					return errors.New("queue")
				}
				return nil
			}
			cleanup := func(string) (map[string]string, error) {
				if tc.name == "cleanup" {
					return nil, errors.New("cleanup")
				}
				return map[string]string{"a": "released"}, nil
			}
			result, status := RemoveManagedEventMember(ctx, db.DB, bson.M{"userId": "u"}, "e", "v", d, queue, cleanup)
			if status != tc.status || (result != nil) != tc.applied || len(db.Commands) != len(tc.steps) {
				t.Fatal(status, result, len(db.Commands), len(tc.steps))
			}
			if tc.name == "accepted" && (!queued || !result.Announce || result.Name != "v" || result.Assets["a"] != "released" || !slices.Equal(result.Accepted, []string{"guest"}) || !slices.Equal(result.ChatUsers, []string{"host", "guest"}) || len(d.intents) != 2) {
				t.Fatal(result, d)
			}
			if tc.name == "invited" && (queued || !result.Pending || len(d.intents) != 0) {
				t.Fatal(result, d)
			}
		})
	}
}
