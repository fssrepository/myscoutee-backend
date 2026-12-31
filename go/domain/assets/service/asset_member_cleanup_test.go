package service

import (
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"testing"
)

func TestClearAssetMembers(t *testing.T) {
	ids, users := []string{"a", "b", "unknown"}, []string{"u"}
	assets := assetRows(assetWithRequests(), bson.M{"assetId": "b"})
	members := assetRows(bson.M{"ownerId": "unknown"}, bson.M{"ownerId": "a"}, bson.M{"ownerId": "a", "userId": "owner"}, bson.M{"ownerId": "a", "userId": "gone", "status": "deleted"}, bson.M{"ownerId": "a", "userId": "u"}, bson.M{"ownerId": "b", "userId": "v"})
	fail, ok := testdb.Failure(), testdb.Written(1)
	if err := clearAssetMembers(t.Context(), nil, nil, nil, "", "", nil); err != nil {
		t.Fatal(err)
	}
	for _, steps := range [][]bson.D{{fail}, {assets, fail}, {assets, members, fail}, {assets, members, testdb.Written(0)}, {assets, members, ok, fail}} {
		if err := clearAssetMembers(t.Context(), testdb.Offline(t, steps...).DB, ids, users, "actor", "now", nil); err == nil {
			t.Fatal("missing error")
		}
	}
	for _, selected := range [][]string{users, nil, {"other"}} {
		db := assetDB(t, assets, members)
		synced := map[string]string{}
		if err := clearAssetMembers(t.Context(), db.DB, ids, selected, "actor", "now", synced); err != nil {
			t.Fatal(err)
		}
		if selected != nil && selected[0] == "other" {
			if len(synced) != 0 || len(db.Commands) != 2 {
				t.Fatal(synced)
			}
			continue
		}
		if synced["a"] != "owner" || db.Commands[2].Lookup("updates", "0", "q", "userId").StringValue() != "u" {
			t.Fatal(synced, db.Commands[2])
		}
	}
}

func TestCleanupEventMembers(t *testing.T) {
	user := bson.M{"userId": "actor"}
	users := []string{"u"}
	for _, event := range []string{"", "e"} {
		var ids []string
		if event == "" {
			ids = users
		}
		if got, err := RemoveEventMembers(t.Context(), nil, event, ids, user, "now", nil, nil); err != nil || got != nil {
			t.Fatal(got, err)
		}
	}
	none, fail := assetRows(), testdb.Failure()
	record := bson.M{"_id": "rec", "ownerId": "e", "subEventId": "s", "assetOwnerUserId": "owner", "assetSettingsByType": bson.M{"Transport": bson.M{"a": bson.M{"addedByUserId": "u"}}}}
	records := assetRows(record, record, bson.M{})
	initial := []bson.D{records, none, none, none}
	allowed := append(initial, borrowAccess()...)
	for _, tc := range []struct {
		name   string
		steps  []bson.D
		failed bool
	}{
		{"read", []bson.D{fail}, true}, {"none", []bson.D{none}, false}, {"request deletion", []bson.D{records, fail}, true},
		{"clear", []bson.D{records, none, fail}, true}, {"access error", append(initial, fail), true},
		{"access denied", initial, false}, {"reload", append(allowed, fail), true},
		{"cleanup", append(allowed, records, fail), true}, {"unchanged", append(allowed, assetRows(bson.M{})), false},
		{"scope", append(allowed, records), true}, {"projection", append(allowed, records), true}, {"complete", append(allowed, records), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := assetDB(t, tc.steps...)
			if tc.name == "scope" {
				failAssetCommand(db, "find", "assets", 3)
			}
			if tc.name == "projection" {
				failAssetCommand(db, "find", "activityResources", 3)
			}
			_, err := RemoveEventMembers(t.Context(), db.DB, "e", users, user, "now", &assetDelivery{}, assetWork(db.DB).Refresh)
			if (err != nil) != tc.failed {
				for _, cmd := range db.Commands {
					t.Log(cmd.Index(0))
				}
				t.Fatal(err)
			}
		})
	}
	for _, failMetrics := range []bool{false, true} {
		db := assetDB(t, records, assetRows(assetWithRequests(borrowRequest("u", "accepted"))))
		if failMetrics {
			failAssetCommand(db, "find", "activityResources", 4)
		}
		_, err := RemoveEventMembers(t.Context(), db.DB, "e", users, user, "now", &assetDelivery{}, assetWork(db.DB).Refresh)
		if (err != nil) != failMetrics {
			t.Fatal(err)
		}
	}
}
