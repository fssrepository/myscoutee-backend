package service

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	media "github.com/fssrepository/myscoutee-base/server/go/domain/media/service"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

type postStore struct {
	media.ObjectStore
	deleted []string
	fail    string
}

func (s *postStore) Delete(_ context.Context, key string) error {
	s.deleted = append(s.deleted, key)
	if key == s.fail {
		return errors.New("delete denied")
	}
	return nil
}

func TestContentPurge(t *testing.T) {
	for collection, run := range map[string]func(context.Context, *mongo.Database, string) error{"userFeedback": PurgeFeedback, "userReports": PurgeReports, "shareTokens": PurgeShareTokens, "photoFeedViews": PurgeFeedViews} {
		db := testdb.Offline(t, testdb.Written(1))
		if err := run(t.Context(), db.DB, "u"); err != nil || db.Commands[0].Lookup("delete").StringValue() != collection {
			t.Fatal(collection, err)
		}
	}
	posts := testdb.Rows("ideaPosts", bson.M{"_id": "post", "imageUrl": "cover", "imageUrls": bson.A{"detail"}})
	for _, tc := range []struct {
		steps   []bson.D
		fail    string
		wantErr bool
	}{
		{[]bson.D{testdb.Failure()}, "", true}, {[]bson.D{testdb.Rows("ideaPosts")}, "", false}, {[]bson.D{posts}, "detail", true}, {[]bson.D{posts, testdb.Written(1)}, "", false},
	} {
		store := &postStore{fail: tc.fail}
		db := testdb.Offline(t, tc.steps...)
		err := PurgeIdeaPosts(t.Context(), db.DB, "u", media.Storage{Store: store})
		if (err != nil) != tc.wantErr || len(db.Commands) != len(tc.steps) {
			t.Fatal(err, db.Commands)
		}
		if tc.fail != "" || len(tc.steps) == 2 {
			if !slices.Equal(store.deleted, []string{"cover", "detail"}) {
				t.Fatal(store.deleted)
			}
		}
	}
}

func TestFeedbackAndReportStorage(t *testing.T) {
	db := testdb.Offline(t, testdb.Written(1))
	id, err := SubmitFeedback(t.Context(), db.DB, "u", "issue", "subject", "details")
	if err != nil || id == "" || db.Commands[0].Lookup("documents", "0", "_id").ObjectID().Hex() != id {
		t.Fatal(id, err)
	}
	inserted := append(testdb.Written(1), bson.E{Key: "upserted", Value: bson.A{bson.M{"_id": "id", "index": 0}}})
	for i, reply := range []bson.D{testdb.Failure(), testdb.DuplicateKey(), testdb.Written(1), inserted} {
		db := testdb.Offline(t, reply)
		id, err := SubmitReport(t.Context(), db.DB, "u", "key", bson.M{"reason": "report"})
		if (err != nil) != (i == 0) || (id != "") != (i == 3) {
			t.Fatal(i, id, err)
		}
	}
	db = testdb.Offline(t, inserted)
	id, err = SubmitGroupReport(t.Context(), db.DB, "u", "group", "details", bson.M{"ownerUserId": "owner", "name": "Club"})
	row := db.Commands[0].Lookup("updates", "0", "u", "$setOnInsert").Document()
	if err != nil || id == "" || row.Lookup("_id").StringValue() != id || row.Lookup("targetUserId").StringValue() != "owner" || row.Lookup("sourceId").StringValue() != "group" {
		t.Fatal(row, err)
	}
}
