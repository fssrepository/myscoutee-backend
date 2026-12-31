package service

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"github.com/fssrepository/myscoutee-base/server/go/domain/accounts/document"
	accounts "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
	media "github.com/fssrepository/myscoutee-base/server/go/domain/media/service"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func eventRows(rows ...bson.M) bson.D { return testdb.Rows("events", rows...) }
func eventValue(v any) bson.D         { return bson.D{{Key: "ok", Value: 1}, {Key: "value", Value: v}} }
func eventCursor() bson.D {
	return bson.D{{Key: "ok", Value: 1}, {Key: "cursor", Value: bson.M{"id": int64(42), "ns": "test.events", "firstBatch": bson.A{}}}}
}
func invalidEventDB(db *testdb.Mock, skip int) *mongo.Database {
	reg := bson.NewRegistry()
	reg.RegisterTypeDecoder(reflect.TypeFor[bson.M](), bson.ValueDecoderFunc(func(dc bson.DecodeContext, r bson.ValueReader, v reflect.Value) error {
		if skip == 0 {
			return errors.New("invalid event")
		}
		skip--
		dc.Registry = bson.NewRegistry()
		dec, err := dc.LookupDecoder(v.Type())
		if err != nil {
			return err
		}
		return dec.DecodeValue(dc, r, v)
	}))
	return db.DB.Client().Database("test", options.Database().SetRegistry(reg))
}

type eventStore struct {
	media.ObjectStore
	keys []string
	fail bool
}

func (s *eventStore) Delete(_ context.Context, key string) error {
	s.keys = append(s.keys, key)
	if s.fail {
		return errors.New("delete denied")
	}
	return nil
}
func TestPurgeOwnedEvents(t *testing.T) {
	ctx := t.Context()
	rows := eventRows(bson.M{"_id": "d", "sourceId": "e", "imageUrl": "image"}, bson.M{"_id": "other"})
	saved := eventValue(bson.M{"_id": "job", "userId": "u", "ownedEventIds": bson.A{"e"}, "status": "running"})
	ok, fail := testdb.Written(1), testdb.Failure()
	for _, tc := range []struct {
		name  string
		steps []bson.D
		fail  bool
	}{
		{"events", []bson.D{fail}, true}, {"progress", []bson.D{rows, fail}, true}, {"media", []bson.D{rows, saved}, true}, {"members", []bson.D{rows, saved, fail}, true}, {"complete", []bson.D{rows, saved, ok, ok}, false},
	} {
		db := testdb.Offline(t, tc.steps...)
		store := &eventStore{fail: tc.name == "media"}
		p := accounts.PurgeContext{DB: db.DB, Job: &document.AccountPurgeJob{ID: "job", UserID: "u", Status: "running"}, Storage: media.Storage{Store: store}}
		if err := PurgeOwnedEvents(ctx, &p); (err != nil) != tc.fail || len(db.Commands) != len(tc.steps) {
			t.Fatal(tc.name, err, len(db.Commands))
		}
		if !tc.fail && (!slices.Equal(store.keys, []string{"image"}) || db.Commands[2].Lookup("deletes", "0", "q", "ownerId", "$in", "0").StringValue() != "e" || db.Commands[3].Lookup("deletes", "0", "q", "_id", "$in", "1").StringValue() != "other") {
			t.Fatal(store.keys, db.Commands)
		}
	}
	db := testdb.Offline(t, fail, ok, ok)
	if DeleteOwnedEvents(ctx, db.DB, media.Storage{}, nil, nil, nil) != nil || PurgeMember(ctx, db.DB, "u") == nil || PurgeMember(ctx, db.DB, "u") != nil || PurgeManagedAdmins(ctx, db.DB, "u") != nil {
		t.Fatal(db.Commands)
	}
}
func TestPurgeEventResourceConflicts(t *testing.T) {
	ctx := t.Context()
	ok, fail := testdb.Written(1), testdb.Failure()
	rows := eventRows(bson.M{}, bson.M{"_id": "r", "assetSettingsByType": bson.M{"car": bson.M{"id": bson.M{"addedByUserId": "u"}}}, "supplyContributionEntriesByAssetId": bson.M{"s": bson.A{nil}}})
	for _, tc := range []struct {
		name   string
		steps  []bson.D
		failed bool
	}{
		{"owner", []bson.D{fail}, true}, {"event", []bson.D{ok, fail}, true}, {"find", []bson.D{ok, ok, fail}, true}, {"decode", []bson.D{ok, ok, rows}, true},
		{"write", []bson.D{ok, ok, rows, fail}, true}, {"conflict", []bson.D{ok, ok, rows, testdb.Written(0)}, true}, {"saved", []bson.D{ok, ok, rows, ok}, false},
	} {
		db := testdb.Offline(t, tc.steps...)
		if tc.name == "decode" {
			db.DB = invalidEventDB(db, 0)
		}
		err := PurgeActivityResources(ctx, db.DB, "u", []string{"e"}, nil)
		if (err != nil) != tc.failed || len(db.Commands) != len(tc.steps) {
			t.Fatal(tc.name, err, len(db.Commands))
		}
		if !tc.failed && db.Commands[3].Lookup("updates", "0", "q", "assetSettingsByType", "car", "id", "addedByUserId").StringValue() != "u" {
			t.Fatal(db.Commands)
		}
	}
	db := testdb.Offline(t, ok, eventRows())
	if err := PurgeActivityResources(ctx, db.DB, "u", nil, nil); err != nil {
		t.Fatal(err)
	}
}
func TestEventOwnershipLookups(t *testing.T) {
	ctx := t.Context()
	row, none, fail := eventRows(bson.M{"sourceId": "e"}), eventRows(), testdb.Failure()
	for _, steps := range [][]bson.D{{row}, {none, row}, {none, none, row}, {none, none, none}, {fail}} {
		db := testdb.Offline(t, steps...)
		got, err := SharedEvent(ctx, db.DB, "e")
		if len(db.Commands) != len(steps) || (err != nil) != reflect.DeepEqual(steps[0], fail) || (got != nil) != reflect.DeepEqual(steps[len(steps)-1], row) {
			t.Fatal(steps, got, err)
		}
	}
	db := testdb.Offline(t, row, row, row, row)
	if got, err := FindByIDOrSourceID(ctx, db.DB, "e"); err != nil || (*got)["sourceId"] != "e" {
		t.Fatal(got, err)
	}
	ids := []string{"e"}
	for _, values := range [][]string{nil, ids} {
		if a, err := ChatNavigationEvents(ctx, db.DB, values); err != nil || len(a) != len(values) {
			t.Fatal(a, err)
		}
		if a, err := StagesForOwners(ctx, db.DB, values); err != nil || len(a) != len(values) {
			t.Fatal(a, err)
		}
		if a, err := ResourcesForOwners(ctx, db.DB, values, ids); err != nil || len(a) != len(values) {
			t.Fatal(a, err)
		}
	}
	if a, err := ResourcesForOwners(ctx, nil, ids, nil); err != nil || a != nil {
		t.Fatal(a, err)
	}
	for k, v := range map[string]string{"active": "A", "draft": "DR", "trash": "T", "under review": "UR", "blocked": "B", "deleted": "D", "inactive": "I", " extra ": "EXTRA"} {
		if NormalizedStatus(k) != v {
			t.Fatal(k)
		}
	}
	if StoredStatus(bson.M{"status": "DR"}) != "DR" || StoredStatus(bson.M{}) != "A" {
		t.Fatal("stored status")
	}
}
func TestVIPPriceAudit(t *testing.T) {
	d := bson.M{"ownerId": "e", "userId": "u", "invitedByUserId": "host"}
	issueVIP(d, nil, false, nil, "at")
	acceptVIP(d, d, nil, "later")
	if d["eventVipPriceAudit"] != nil {
		t.Fatal(d)
	}
	issueVIP(d, d, true, 42, "at")
	issueVIP(d, d, true, 99, "at")
	acceptVIP(d, d, 42, "later")
	acceptVIP(d, d, 99, "again")
	priceAudit(d, d, "accepted", "u", "again", 99)
	if got := d["eventVipPriceAudit"].(bson.A); len(got) != 2 || got[1].(bson.M)["pricing"] != 42 || d["eventVipAcceptedAtIso"] != "later" {
		t.Fatal(d)
	}
	issueVIP(d, d, true, 64, "new")
	if len(d["eventVipPriceAudit"].(bson.A)) != 3 {
		t.Fatal(d)
	}
}
