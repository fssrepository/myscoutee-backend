package service

import (
	groups "github.com/fssrepository/myscoutee-backend/go/domain/groups/api"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"slices"
	"testing"
	"time"
)

func TestEnqueueRecomputeExhaustedConflicts(t *testing.T) {
	previous := rateRows(bson.M{"_id": "t", "status": "running", "version": int64(1)})
	db := testdb.Offline(t, slices.Repeat([]bson.D{previous, testdb.Written(0)}, 5)...)
	err := enqueueAfter(t.Context(), db.DB, recomputeTarget{kind: "USER", id: "a", reason: "USER_CHANGED"}, 10)
	if err == nil || len(db.Commands) != 10 {
		t.Fatalf("queued after five unmatched writes: err=%v, commands=%d", err, len(db.Commands))
	}
}

func TestAffinityQueueConflictsAndLeases(t *testing.T) {
	ctx := t.Context()
	fail, ok, none := testdb.Failure(), testdb.Written(1), rateRows()
	const future = "2099-01-01T10:00:00Z"
	running := rateRows(bson.M{"_id": "t", "version": int64(4), "reasons": bson.A{"changed"}, "availableAtIso": future, "status": "running", "pendingCounterTracked": true})
	previous := func(status, at string) bson.D {
		return rateRows(bson.M{"_id": int64(2), "version": int64(2), "availableAtIso": at, "status": status})
	}
	target := recomputeTarget{kind: "USER", id: "a", reason: "changed"}
	for _, tc := range []struct {
		name  string
		steps []bson.D
		fail  bool
	}{
		{"read", []bson.D{fail}, true}, {"insert", []bson.D{none, fail}, true}, {"counter", []bson.D{none, ok, fail}, true},
		{"write", []bson.D{running, fail}, true}, {"running", []bson.D{running, ok}, false},
		{"insert race", []bson.D{none, testdb.DuplicateKey(), running, ok}, false},
		{"update race", []bson.D{running, testdb.Written(0), running, ok}, false},
		{"pending", []bson.D{previous("pending", future), ok, ok}, false},
		{"completed", []bson.D{previous("completed", future), ok, ok}, false},
		{"overdue", []bson.D{previous("pending", metAt), ok, ok}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			err := enqueueAfter(ctx, db.DB, target, 4)
			if (err != nil) != tc.fail || len(db.Commands) != len(tc.steps) {
				t.Fatal(err, len(db.Commands))
			}
			if tc.fail {
				return
			}
			i := 1
			if len(db.Commands) == 4 {
				i = 3
			}
			update := db.Commands[i].Lookup("updates", "0", "u", "$set").Document()
			rerun := tc.name == "running" || i == 3
			if update.Lookup("rerunRequested").Boolean() != rerun || (update.Lookup("status").Type == 0) != rerun || (update.Lookup("availableAtIso").StringValue() == future) != (rerun || tc.name == "pending") {
				t.Fatal(update)
			}
			if vals, _ := update.Lookup("reasons").Array().Values(); len(vals) != 1 {
				t.Fatal(vals)
			}
		})
	}
}

func TestRecomputeTriggers(t *testing.T) {
	ctx := t.Context()
	fail, ok, none := testdb.Failure(), testdb.Written(1), rateRows()
	if EnsureRecomputeIndexes(ctx, testdb.Offline(t, fail).DB) == nil || EnsureRecomputeIndexes(ctx, testdb.Offline(t, ok, ok).DB) != nil {
		t.Fatal("indexes")
	}
	if AssetRequestsChanged(ctx, nil, "", "") != nil || EventChanged(ctx, nil, "", "") != nil {
		t.Fatal("empty target")
	}
	db := testdb.Offline(t, fail, fail, fail)
	if AssetRequestsChanged(ctx, db.DB, "a", "u") == nil || EventChanged(ctx, db.DB, "e", "u") == nil || UserChanged(ctx, db.DB, bson.M{"userId": "a", "workspaceGroupId": "missing"}) == nil {
		t.Fatal("lost scope lookup failure")
	}
	config := rateRows(bson.M{"jobs": bson.M{"userChangedDebounceSeconds": -1, "eventChangedDebounceSeconds": 2, "eventMembersChangedDebounceSeconds": 3, "assetRequestsChangedDebounceSeconds": 4}})
	user := bson.M{"userId": "u", "workspaceGroupId": groups.BaseIDs[1], "profileStatus": "public"}
	for _, tc := range []struct {
		name            string
		seconds, writes int
	}{
		{"user", 0, 2}, {"status", 60, 2}, {"config", 86400, 1}, {"event", 2, 4}, {"members", 3, 4}, {"requests", 4, 1}, {"defaults", 300, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var err error
			var db *testdb.Mock
			switch tc.name {
			case "user":
				db = ratingDB(t, config)
				err = UserChanged(ctx, db.DB, user)
			case "status":
				db = ratingDB(t)
				err = AdminStatusChanged(ctx, db.DB, user)
			case "config":
				db = ratingDB(t)
				err = enqueue(ctx, db.DB, recomputeTarget{kind: "CONFIG", id: "c", reason: "AFFINITY_CONFIG_CHANGED", configDelay: 100000})
			case "event":
				db = ratingDB(t, none, config)
				err = EventChanged(ctx, db.DB, "e", "u")
			case "members":
				db = ratingDB(t, none, config)
				err = EventMembersChanged(ctx, db.DB, "e", "u")
			case "requests":
				db = ratingDB(t, none, config)
				err = AssetRequestsChanged(ctx, db.DB, "a", "u")
			case "defaults":
				db = ratingDB(t, rateRows(bson.M{}))
				err = UserChanged(ctx, db.DB, bson.M{"userId": "u"})
			}
			if err != nil {
				t.Fatal(err)
			}
			item := db.Commands[len(db.Commands)-1-tc.writes].Lookup("documents", "0").Document()
			created, _ := time.Parse(time.RFC3339Nano, item.Lookup("createdDate").StringValue())
			due, _ := time.Parse(time.RFC3339Nano, item.Lookup("availableAtIso").StringValue())
			if due.Sub(created) != time.Duration(tc.seconds)*time.Second {
				t.Fatal(item)
			}
		})
	}
	if EventChanged(ctx, testdb.Offline(t, none, none, none, ok, ok, fail).DB, "e", "u") == nil {
		t.Fatal("event counter error lost")
	}
}
