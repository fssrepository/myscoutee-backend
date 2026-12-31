package lifecycle

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	changes "github.com/fssrepository/myscoutee-base/server/go/common/config/mongo"
)

func TestLifecycleInitializationAndIdempotentCompletion(t *testing.T) {
	db := testdb.Offline(t, testdb.Failure(), testdb.Written(1), testdb.Written(1), testdb.Written(0))
	c := db.DB.Collection("events")
	if EnsureIndex(t.Context(), c) == nil {
		t.Fatal("failed initialization ignored")
	}
	if err := EnsureIndex(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	if err := Complete(t.Context(), c, "event", "work"); err != nil {
		t.Fatal(err)
	}
	index := db.Commands[2].Lookup("indexes", "0").Document()
	update := db.Commands[3].Lookup("updates", "0").Document()
	if !index.Lookup("sparse").Boolean() || index.Lookup("key", "lifecycleWork.id").AsInt64() != 1 || update.Lookup("q", "lifecycleWork.id").StringValue() != "work" || update.Lookup("u", "$pull", "lifecycleWork", "id").StringValue() != "work" || update.Lookup("u", "$inc", "version").AsInt64() != 1 {
		t.Fatal(index, update)
	}
	for _, value := range []any{int32(2), int64(2), 2} {
		if Revision(value) != 2 {
			t.Fatal(value)
		}
	}
	if Revision("2") != -1 {
		t.Fatal("invalid revision")
	}
}

func TestRecoveryDrainsBatchAndReschedulesOnlyOutstandingWork(t *testing.T) {
	rows := testdb.Rows("events", bson.M{"_id": "a"}, bson.M{"_id": "b"})
	empty := testdb.Rows("events")
	fail := testdb.Failure()
	for _, tc := range []struct {
		name          string
		steps         []bson.D
		retry, failed bool
	}{
		{"lookup", []bson.D{fail}, false, true}, {"idle", []bson.D{empty}, false, false}, {"drained", []bson.D{rows, empty}, false, false}, {"pending", []bson.D{rows, rows}, true, true}, {"lookup after delivery", []bson.D{rows, fail}, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				db := testdb.Offline(t, tc.steps...)
				var ids []string
				failure := errors.New("delivery unavailable")
				w := Recovery{Name: "recover", Collection: "events", Projection: bson.M{"_id": 1}, Deliver: func(_ context.Context, _ *mongo.Database, row bson.M) error {
					ids = append(ids, row["_id"].(string))
					if tc.retry && len(ids) == 1 {
						return failure
					}
					return nil
				}}
				w.Watch(&changes.Changes{}, db.DB)
				sub := w.subscription(db.DB)
				next, err := sub.Run(t.Context())
				if (err != nil) != tc.failed || next.IsZero() == tc.retry || tc.retry && (!errors.Is(err, failure) || time.Until(next) != 10*time.Second) {
					t.Fatal(next, err)
				}
				if len(tc.steps) == 2 && !slices.Equal(ids, []string{"a", "b"}) || db.Commands[0].Lookup("limit").AsInt64() != 20 || !slices.Equal(sub.Fields, []string{"lifecycleWork"}) {
					t.Fatal(ids, db.Commands)
				}
			})
		})
	}
}
