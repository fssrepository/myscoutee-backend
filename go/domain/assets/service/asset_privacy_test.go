package service

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"github.com/fssrepository/myscoutee-base/server/go/domain/accounts/document"
	accounts "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
	media "github.com/fssrepository/myscoutee-base/server/go/domain/media/service"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func assetRows(rows ...bson.M) bson.D { return testdb.Rows("assets", rows...) }
func assetValue(row any) bson.D       { return bson.D{{Key: "ok", Value: 1}, {Key: "value", Value: row}} }

type assetStorage struct {
	media.ObjectStore
	keys []string
	fail bool
}

func (s *assetStorage) Delete(_ context.Context, key string) error {
	s.keys = append(s.keys, key)
	if s.fail {
		return errors.New("delete denied")
	}
	return nil
}

func TestAssetPurge(t *testing.T) {
	rows := assetRows(bson.M{"assetId": "a", "imageUrl": "image"}, bson.M{"assetId": ""}, bson.M{})
	saved := assetValue(bson.M{"_id": "job", "userId": "u", "status": "running", "ownedAssetIds": bson.A{"a"}})
	fail := testdb.Failure()
	for i, steps := range [][]bson.D{{fail}, {rows, fail}, {rows, saved}, {rows, saved}} {
		store := &assetStorage{fail: i == 2}
		db := testdb.Offline(t, steps...)
		p := &accounts.PurgeContext{DB: db.DB, Job: &document.AccountPurgeJob{ID: "job", UserID: "u", Status: "running"}, Storage: media.Storage{Store: store}}
		ids, err := PurgeOwnedMedia(t.Context(), p)
		if (err == nil) != (i == 3) || i < 2 && len(store.keys) != 0 || i >= 2 && (!slices.Equal(store.keys, []string{"image"}) || !slices.Equal(ids, []string{"a"})) {
			t.Fatal(i, ids, err, store.keys)
		}
	}
	db := testdb.Offline(t, testdb.Written(1), testdb.Written(1))
	for _, ids := range [][]string{nil, {"a"}} {
		if err := DeleteOwnedRecords(t.Context(), db.DB, "u", ids); err != nil {
			t.Fatal(err)
		}
	}
	if err := PurgeRequests(t.Context(), db.DB, "u"); err != nil || len(db.Commands) != 2 || db.Commands[0].Lookup("deletes", "0", "q", "ownerUserId").StringValue() != "u" || db.Commands[1].Lookup("updates", "0", "u", "$pull", "requests", "userId").StringValue() != "u" {
		t.Fatal(err, db.Commands)
	}
}

func TestAssetLookup(t *testing.T) {
	empty, row := assetRows(), assetRows(bson.M{"assetId": "a", "ownerUserId": "u"})
	for _, tc := range []struct {
		steps       []bson.D
		found, fail bool
	}{{[]bson.D{testdb.Failure()}, false, true}, {[]bson.D{empty, empty}, false, false}, {[]bson.D{empty, row}, true, false}, {[]bson.D{row}, true, false}} {
		db := testdb.Offline(t, tc.steps...)
		got, err := SharedAsset(t.Context(), db.DB, "a")
		if (err != nil) != tc.fail || (got != nil) != tc.found || len(db.Commands) != len(tc.steps) {
			t.Fatal(got, err)
		}
	}
	db := testdb.Offline(t, row, row)
	if got, err := FindByIDOrAssetID(t.Context(), db.DB, "a"); err != nil || (*got)["ownerUserId"] != "u" {
		t.Fatal(got, err)
	}
	ids := []string{"a"}
	for _, tc := range []struct {
		owners, ids []string
		want        int
	}{{nil, nil, 0}, {nil, ids, 0}, {[]string{"u"}, ids, 1}} {
		if got, err := FindByOwnersAndIDs(t.Context(), db.DB, tc.owners, tc.ids); err != nil || len(got) != tc.want {
			t.Fatal(got, err)
		}
	}
}
