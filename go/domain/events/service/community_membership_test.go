package service

import (
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"testing"
)

func TestCommunityMemberCounters(t *testing.T) {
	ok, fail, miss := testdb.Written(1), testdb.Failure(), testdb.Written(0)
	member := bson.M{"_id": "m", "userId": "u", "status": "accepted", "role": "Admin", "groupCounterState": bson.M{"revision": int32(2), "bucket": "hosting"}}
	pending := bson.M{"_id": "m", "userId": "u", "groupCounterState": counterState(member, nil)}
	if state := counterState(member, member); state["revision"] != int64(2) || state["pending"] != nil {
		t.Fatal(state)
	}
	if state := counterState(nil, member); state["bucket"] != nil || state["pending"].(bson.M)["deltas"].(bson.M)["groups_hosting"] != -1 {
		t.Fatal(state)
	}
	for _, transition := range []bool{false, true} {
		run, name := RegisterCommunityMember, "register"
		if transition {
			run, name = TransitionCommunityMember, "transition"
		}
		for _, tc := range []struct {
			name   string
			prev   bson.M
			steps  []bson.D
			status int
		}{
			{"flush previous", pending, []bson.D{fail}, 503},
			{"write", member, []bson.D{fail}, 503},
			{"raced", member, []bson.D{miss}, 409},
			{"counter", member, []bson.D{ok, fail}, 503},
			{"saved", member, []bson.D{ok, ok, ok}, 200},
			{"duplicate", nil, []bson.D{testdb.DuplicateKey()}, 409},
			{"insert", nil, []bson.D{fail}, 503},
			{"created", nil, []bson.D{ok, ok, ok}, 200},
		} {
			if transition && tc.prev == nil {
				continue
			}
			t.Run(name+"/"+tc.name, func(t *testing.T) {
				db := testdb.Offline(t, tc.steps...)
				next := bson.M{"_id": "m", "userId": "u", "status": "pending", "requestKind": "invite", "unrelated": "ignore"}
				if status := run(t.Context(), db.DB, next, tc.prev); status != tc.status || len(db.Commands) != len(tc.steps) {
					t.Fatal(status, len(db.Commands))
				}
				if tc.name == "saved" {
					inc := db.Commands[1].Lookup("updates", "0", "u", "$inc").Document()
					if inc.Lookup("menuCounters.groups_hosting").AsInt64() != -1 || inc.Lookup("menuCounters.groups_invitations").AsInt64() != 1 || db.Commands[2].Lookup("updates", "0", "q", "groupCounterState.revision").AsInt64() != 3 {
						t.Fatal(db.Commands)
					}
					if transition && db.Commands[0].Lookup("updates", "0", "u", "$set", "unrelated").Type != 0 {
						t.Fatal(db.Commands[0])
					}
				}
			})
		}
	}
}

func TestCounterRecovery(t *testing.T) {
	old := eventRows(bson.M{"_id": "m", "userId": "u", "status": "accepted"})
	var batch []bson.M
	for range 50 {
		batch = append(batch, bson.M{"groupCounterState": bson.M{"revision": 1}})
	}
	ok, fail := testdb.Written(1), testdb.Failure()
	for _, tc := range []struct {
		name      string
		steps     []bson.D
		fail, due bool
	}{
		{"read", []bson.D{fail}, true, false},
		{"initialize", []bson.D{old, fail}, true, false},
		{"newer", []bson.D{old, testdb.Written(0)}, false, false},
		{"increment", []bson.D{old, ok, fail}, true, false},
		{"recover", []bson.D{old, ok, ok, ok}, false, false},
		{"more", []bson.D{eventRows(batch...)}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			sub := new(eventStream)
			WatchMembershipCounters(sub, db.DB)
			next, err := sub.Run(t.Context())
			if (err != nil) != tc.fail || next.IsZero() == tc.due || len(db.Commands) != len(tc.steps) {
				t.Fatal(next, err, len(db.Commands))
			}
		})
	}
}

func TestTournamentPending(t *testing.T) {
	ok, fail, none := testdb.Written(1), testdb.Failure(), eventRows()
	count := eventRows(bson.M{"n": 2})
	metrics := eventRows(bson.M{"groupResourceMetricsByAssetOwnerId": bson.M{"room": bson.M{"owner": bson.M{"car": bson.M{"pending": 3}}}}})
	list := eventRows(bson.M{}, bson.M{"mode": "Mingle"}, bson.M{"subEvents": bson.A{bson.M{"id": "s"}, bson.M{"id": "other", "groupsPending": 4}}})
	mingle := eventRows(bson.M{"mode": "Mingle"}, bson.M{"mode": "Mingle"})
	for _, tc := range []struct {
		name, owner, sub string
		steps            []bson.D
		fail             bool
	}{
		{"no owner", "", "s", nil, false}, {"no sub", "e", "", nil, false},
		{"count", "e", "s", []bson.D{fail}, true},
		{"metrics", "e", "s", []bson.D{count, fail}, true},
		{"events", "e", "s", []bson.D{count, none, fail}, true},
		{"update", "e", "s", []bson.D{count, none, list, fail}, true},
		{"patch", "e:slot:x", "s", []bson.D{count, metrics, list, ok}, false},
		{"round error", "e", "mingle-round-1", []bson.D{count, none, mingle, fail}, true},
		{"round", "e", "mingle-round-1", []bson.D{count, none, mingle, count, metrics, ok, ok}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			if err := syncTournamentParent(t.Context(), db.DB, tc.owner, tc.sub); (err != nil) != tc.fail || len(db.Commands) != len(tc.steps) {
				t.Fatal(err, len(db.Commands))
			}
			if tc.name == "patch" {
				set := db.Commands[3].Lookup("updates", "0", "u", "$set").Document()
				if set.Lookup("activity").AsInt64() != 9 || set.Lookup("subEvents.0.groupsPending").AsInt64() != 5 {
					t.Fatal(set)
				}
			}
			if tc.name == "round" && db.Commands[6].Lookup("updates", "0", "u", "$set", "activity").AsInt64() != 5 {
				t.Fatal(db.Commands)
			}
		})
	}
}
