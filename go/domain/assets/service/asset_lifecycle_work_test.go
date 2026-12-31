package service

import (
	"context"
	"errors"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	notify "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/api"
	jobs "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/service"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func assetWork(db *mongo.Database) AssetLifecycleWork {
	return AssetLifecycleWork{
		Outbox:   jobs.Outbox{DB: db},
		Project:  func(context.Context, *mongo.Database, string, string, int64, bool, string) error { return nil },
		Refresh:  func(context.Context, *mongo.Database, string) error { return nil },
		Moderate: func(context.Context, *mongo.Database, bson.M) int { return 200 },
	}
}

// After the scripted reads, use empty result sets and acknowledge writes.
func assetDB(t *testing.T, replies ...bson.D) *testdb.Mock {
	t.Helper()
	db := testdb.Offline(t)
	db.Respond = func(cmd string, body bson.M) bson.D {
		if i := len(db.Commands) - 1; i < len(replies) {
			return replies[i]
		}
		switch cmd {
		case "find", "aggregate":
			if body[cmd] == "affinityRecomputeTasks" {
				return testdb.Rows("affinityRecomputeTasks", bson.M{"_id": "job", "version": 1, "pendingCounterTracked": true})
			}
			return testdb.Rows(body[cmd].(string))
		case "update", "delete", "insert":
			return testdb.Written(1)
		case "findAndModify":
			if body[cmd] == "notificationOutbox" {
				return assetValue(body["update"].(bson.M)["$setOnInsert"])
			}
			return assetValue(nil)
		case "distinct":
			return assetDistinct()
		default:
			t.Fatalf("unexpected command %s", cmd)
			return nil
		}
	}
	return db
}

func TestAssetLifecycleEffects(t *testing.T) {
	asset := bson.M{"ownerUserId": "old", "version": int64(4), "assetId": "a", "_id": "row"}
	for _, owner := range []string{"", "other", "old", "new"} {
		patch := bson.M{"ownerUserId": owner}
		if err := prepareAssetEffect(asset, patch, "new", "", nil, []string{"u", "u"}); err != nil {
			t.Fatal(err)
		}
		e := patch["lifecycleWork"].(bson.A)[0].(assetEffect)
		if e.ID == "" || !e.Available || e.Revision != 5 || len(e.CounterUsers) != 1 || (e.PreviousOwner == "old") != (owner == "new") {
			t.Fatal(e)
		}
	}
	if err := prepareAssetEffect(asset, bson.M{"ownerUserId": "old"}, "old", "hidden", nil, nil); err != nil {
		t.Fatal(err)
	}
	asset["lifecycleWork"] = make(bson.A, 32)
	if prepareAssetEffect(asset, bson.M{}, "u", "hidden", nil, nil) == nil {
		t.Fatal("overflow")
	}
	for _, bad := range []any{func() {}, bson.M{"id": bson.A{}}, assetEffect{}} {
		asset["lifecycleWork"] = bson.A{bad}
		if assetWork(nil).Deliver(t.Context(), nil, asset) == nil {
			t.Fatal("invalid effect accepted")
		}
	}
	db := assetDB(t)
	w := assetWork(db.DB)
	var projected, refreshed int
	w.Project = func(_ context.Context, _ *mongo.Database, kind, id string, revision int64, available bool, reason string) error {
		if kind != "asset" || id != "a" || revision != 5 {
			t.Fatal(kind, id, revision)
		}
		projected++
		return nil
	}
	w.Refresh = func(_ context.Context, _ *mongo.Database, id string) error {
		if id != "u" {
			t.Fatal(id)
		}
		refreshed++
		return nil
	}
	asset["lifecycleWork"] = bson.A{bson.M{"id": "first", "profileStatus": true, "revision": 5}, assetEffect{ID: "second", Revision: 5, PreviousOwner: "old", Actor: "new", Notification: &notify.NotificationIntent{}, CounterUsers: []string{"u"}}}
	rec := w.Recovery()
	if err := rec.Deliver(t.Context(), db.DB, asset); err != nil || projected != 2 || refreshed != 1 || rec.Collection != "assets" {
		t.Fatal(err, projected, refreshed)
	}
	if got := db.Commands[1].Lookup("updates", "0", "u", "$set", "ownerUserId").StringValue(); got != "new" {
		t.Fatal(got)
	}
}

func TestAssetDeliveryStopsOnFailure(t *testing.T) {
	fail := errors.New("stopped")
	for _, stage := range []string{"owner", "projection", "notification", "affinity", "refresh", "complete"} {
		t.Run(stage, func(t *testing.T) {
			db := testdb.Offline(t, testdb.Failure())
			w := assetWork(db.DB)
			e := assetEffect{ID: "id", ProfileStatus: true}
			switch stage {
			case "owner":
				e.PreviousOwner = "old"
			case "projection":
				w.Project = func(context.Context, *mongo.Database, string, string, int64, bool, string) error { return fail }
			case "notification":
				e.Notification = &notify.NotificationIntent{Type: "test", RecipientUserIDs: []string{"u"}}
			case "affinity":
				e.ProfileStatus = false
			case "refresh":
				e.CounterUsers = []string{"u"}
				w.Refresh = func(context.Context, *mongo.Database, string) error { return fail }
			}
			if err := w.Deliver(t.Context(), db.DB, bson.M{"assetId": "a", "lifecycleWork": bson.A{e}}); err == nil {
				t.Fatal(stage)
			}
		})
	}
	current := bson.M{"_id": "id", "removed": true}
	next, err := updateAssetSnapshot(t.Context(), testdb.Offline(t, testdb.Written(1)).DB, current, bson.M{"status": "A"}, "removed")
	if err != nil || next["removed"] != nil || current["removed"] != true {
		t.Fatal(next, err)
	}
}
