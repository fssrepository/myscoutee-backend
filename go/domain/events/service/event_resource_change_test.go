package service

import (
	"context"
	"errors"
	"slices"
	"testing"

	shared "github.com/fssrepository/myscoutee-backend/go/common/dto"
	assets "github.com/fssrepository/myscoutee-backend/go/domain/assets/dto"
	"github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func resourceChanges(db *mongo.Database, failure string) ResourceChanges {
	return ResourceChanges{DB: db, Outbox: &eventDelivery{fail: failure == "delivery"}, Details: resourceCards(failure == "cards"),
		Assignable: func(context.Context, *mongo.Database, bson.M, string, string, []string) ([]assets.AssetDetail, error) {
			if failure == "cards" {
				return nil, errors.New(failure)
			}
			return []assets.AssetDetail{{ID: "car", Title: "Car"}, {ID: "box", Title: "Box"}}, nil
		},
		DeleteRequests: func(_ context.Context, assetOwner string, ids []string, owner, sub, actor, now string) error {
			if failure == "delete" || assetOwner != "u" || !slices.Equal(ids, []string{"car"}) || actor != "u" || now == "" {
				return errors.New("delete requests")
			}
			return nil
		}}
}
func TestResourceRemoval(t *testing.T) {
	ctx := t.Context()
	user := bson.M{"userId": "u"}
	type request = shared.ActivitySubEventAssetRemovalRequest
	q := request{OwnerID: "e", SubEventID: "main-event:e", AssetID: "car"}
	if result, err := (ResourceChanges{}).RemoveAssignment(ctx, nil, q); err != nil || result != nil {
		t.Fatal(err)
	}
	for _, invalid := range []request{{}, {OwnerID: "e"}, {OwnerID: "e", SubEventID: "s"}} {
		if result, err := (ResourceChanges{}).RemoveAssignment(ctx, user, invalid); err != nil || result != nil {
			t.Fatal(err)
		}
	}
	none, fail, ok := eventRows(), testdb.Failure(), testdb.Written(1)
	row := eventRows(resourceFixture())
	pair := resourceFixture()
	resourceMap(pair, "assetAssignmentIds")["Transport"] = bson.A{"car", "other"}
	removed := func(tail ...bson.D) []bson.D { return append([]bson.D{row, ok, none, none, none, none, none}, tail...) }
	for _, tc := range []struct {
		name  string
		steps []bson.D
		fail  bool
	}{
		{"find", []bson.D{fail}, true}, {"unmanaged", []bson.D{eventRows(bson.M{})}, false}, {"cards", []bson.D{row}, true},
		{"details", []bson.D{eventRows(pair), fail}, true}, {"write", []bson.D{row, fail}, true}, {"notify", []bson.D{row, ok, fail}, true},
		{"delete", removed(), true}, {"counter", removed(fail), true}, {"refresh", removed(none, none, fail), true},
		{"cleared", removed(none, none, none, none, ok, none), false}, {"totals", removed(row, none, none, none, ok, none), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			result, err := resourceChanges(db.DB, tc.name).RemoveAssignment(ctx, user, q)
			if (err != nil) != tc.fail || len(db.Commands) != len(tc.steps) || !tc.fail && tc.name != "unmanaged" && (result == nil || len(result.AssetAssignmentIDs["Transport"]) > 0) {
				t.Fatal(result, err, len(db.Commands))
			}
		})
	}
}
func TestRemoveResourceReferences(t *testing.T) {
	none, fail, ok := eventRows(), testdb.Failure(), testdb.Written(1)
	ctx := t.Context()
	if RemoveAssetFromResourceAssignments(ctx, nil, "", "u", "now") != nil {
		t.Fatal("empty")
	}
	extra := resourceFixture()
	resourceMap(extra, "assetAssignmentIds")["Transport"] = bson.A{"car", "bus"}
	blank, missing := resourceFixture(), resourceFixture()
	delete(blank, "ownerId")
	delete(missing, "subEventId")
	rows := eventRows(bson.M{}, blank, missing, resourceFixture(), resourceFixture())
	for i, steps := range [][]bson.D{{fail}, {eventRows(extra), fail}, {rows, fail}, {rows, ok, ok, ok, ok, none, none, none, none, ok, none}} {
		db := testdb.Offline(t, steps...)
		if err := RemoveAssetFromResourceAssignments(ctx, db.DB, "car", "u", "now"); (err == nil) != (i == 3) || len(db.Commands) != len(steps) {
			t.Fatal(i, err, len(db.Commands))
		}
	}
	for _, args := range [][3]string{{"id", "", "u"}, {"id", "u", ""}, {"id", "u", "u"}, {"", "u", "v"}, {"a.b", "u", "v"}, {"$id", "u", "v"}} {
		if moved, err := TransferScopedAssetManager(ctx, nil, "e", "s", args[0], args[1], args[2]); moved || err != nil {
			t.Fatal(args, moved, err)
		}
	}
	miss := testdb.Written(0)
	for i, steps := range [][]bson.D{{fail}, {miss, miss, miss}, {miss, ok, none, none, ok, none}} {
		db := testdb.Offline(t, steps...)
		moved, err := TransferScopedAssetManager(ctx, db.DB, "e", "s", "a", "u", "v")
		if (err != nil) != (i == 0) || moved != (i == 2) || len(db.Commands) != len(steps) {
			t.Fatal(i, err, moved, len(db.Commands))
		}
		if moved && db.Commands[1].Lookup("updates", "0", "q", "assetSettingsByType.Accommodation.a.addedByUserId").StringValue() != "u" {
			t.Fatal(db.Commands)
		}
	}
}
func TestAssignmentSubject(t *testing.T) {
	ctx := t.Context()
	fail, none, found := testdb.Failure(), eventRows(), eventRows(bson.M{"status": "accepted"})
	user := bson.M{"userId": "u"}
	access := func(tail ...bson.D) []bson.D {
		return append(append(eventPermission(true), eventPermission(true)...), tail...)
	}
	subject := func(tail ...bson.D) []bson.D {
		return append(append(append(eventPermission(true), eventRows(bson.M{"userId": "v"})), none, eventRows(bson.M{"creatorUserId": "v"}), memberPolicy("actorCanManageEvent"), none), tail...)
	}
	for _, tc := range []struct {
		owner, actor, target string
		steps                []bson.D
		code                 int
	}{
		{"e", "", "u", nil, 403}, {"", "u", "u", nil, 403}, {"e", "u", "u", []bson.D{fail}, 503},
		{"e", "u", "u", append(eventPermission(false), fail), 503}, {"e", "u", "v", eventPermission(false), 403},
		{"e", "u", "v", append(eventPermission(true), fail), 503}, {"e", "u", "u", append(eventPermission(true), eventPermission(false)...), 403},
		{":s:g", "u", "u", access(), 200}, {"e:s:", "u", "u", access(), 200},
		{"e:s:g", "u", "v", subject(found, found, found, none), 403}, {"e:s:g", "u", "v", subject(found, found, found, found), 200},
	} {
		db := testdb.Offline(t, tc.steps...)
		user["userId"] = tc.actor
		result, code := assignmentSubject(ctx, db.DB, user, tc.owner, "s", tc.target)
		if code != tc.code || len(db.Commands) != len(tc.steps) || code == 200 && result["userId"] != tc.target {
			t.Fatal(tc.owner, tc.target, code, len(db.Commands), len(tc.steps))
		}
	}
}
func TestSupplyAssignmentChanges(t *testing.T) {
	type entry = shared.SubEventSupplyContributionEntry
	q := dto.ActivitySubEventResourceState{OwnerID: " e ", AssetAssignmentIDs: map[string][]string{"Supplies": {"box", " box "}, "empty": {}}, AssetSettingsByType: map[string]map[string]shared.SubEventAssignedAssetSettings{"empty": {" ": {}}, "Supplies": {"box": {AddedByUserID: new(" u "), CapacityMax: new(-1), Routes: []string{"a", " a "}, RouteEnabled: new(false)}, "other": {}}}, SupplyContributionEntriesByAssetID: map[string][]entry{"": {{}}, "empty": {}, "box": {{ID: "keep", Quantity: 2, UserID: "u"}, {Quantity: 1}}}}
	r := assignmentRecord(q, "now")
	setting := resourceMap(resourceMap(resourceMap(r, "assetSettingsByType"), "Supplies"), "box")
	if r["ownerId"] != "e" || setting["capacityMax"] != 0 || setting["routeEnabled"] != false || len(setting["routes"].(bson.A)) != 1 || setting["addedByUserId"] != "u" {
		t.Fatal(r)
	}
	before := bson.M{"supplyContributionEntriesByAssetId": bson.M{"box": bson.A{nil, bson.M{"_id": "keep", "userId": "u", "quantity": 2}, bson.M{"_id": "gone", "quantity": 4}, bson.M{"quantity": 1}, bson.M{"_id": "zero"}}}}
	changes, valid := supplyChanges(before, r)
	if !valid || len(changes) != 3 || changes[0].action != "" || changes[1].action != "added" || changes[1].entry == "" || changes[2].entry != "gone" {
		t.Fatal(valid, changes)
	}
}
func TestReplaceResourceAssignment(t *testing.T) {
	type state = dto.ActivitySubEventResourceState
	type settings = shared.SubEventAssignedAssetSettings
	ctx := t.Context()
	user := bson.M{"userId": "u"}
	for _, q := range []state{{}, {OwnerID: "e"}, {OwnerID: "e", SubEventID: "s"}} {
		if r, code := (ResourceChanges{}).Replace(ctx, user, q); r != nil || code != 200 {
			t.Fatal(r, code)
		}
	}
	q := state{OwnerID: "e", SubEventID: "main-event:e", AssetOwnerUserID: "u"}
	add := q
	add.AssetAssignmentIDs = map[string][]string{"Transport": {"car", "unknown"}}
	supply := q
	supply.AssetAssignmentIDs = map[string][]string{"Supplies": {"box"}}
	change := q
	change.SupplyContributionEntriesByAssetID = map[string][]shared.SubEventSupplyContributionEntry{"box": {{ID: "item", UserID: "v", Quantity: 2}}}
	oldSupply := eventRows(bson.M{"assetOwnerUserId": "u", "assetAssignmentIds": bson.M{"Supplies": bson.A{"box"}}, "supplyContributionEntriesByAssetId": bson.M{"box": bson.A{bson.M{"_id": "item", "userId": "u", "quantity": 2}}}})
	take := add
	take.AssetSettingsByType = map[string]map[string]settings{"Transport": {"car": {AddedByUserID: new("x")}}}
	row := resourceFixture()
	row["recordId"] = "existing"
	row["syncKey"] = "sync"
	old := eventRows(row)
	other := resourceFixture()
	resourceMap(resourceMap(resourceMap(other, "assetSettingsByType"), "Transport"), "car")["addedByUserId"] = "x"
	none, fail, ok := eventRows(), testdb.Failure(), testdb.Written(1)
	saved := func(first bson.D, tail ...bson.D) []bson.D {
		return append([]bson.D{first, none, none, ok, none, none}, tail...)
	}
	for _, tc := range []struct {
		name  string
		q     state
		steps []bson.D
		code  int
	}{
		{"permission", q, []bson.D{fail}, 503}, {"rows", q, []bson.D{fail}, 503}, {"cards", q, []bson.D{none}, 503},
		{"change manager", take, []bson.D{old}, 409}, {"change contributor", change, []bson.D{oldSupply}, 409}, {"remove other", q, []bson.D{eventRows(other)}, 403},
		{"details", q, []bson.D{none, fail}, 503}, {"insert", q, []bson.D{none, none, none, fail}, 503}, {"counter", q, []bson.D{none, none, none, ok, fail}, 503},
		{"supply", supply, saved(none, fail), 503}, {"notify", q, saved(old, fail), 503}, {"delete", q, saved(old, none, none, none, none, none), 503},
		{"refresh", q, saved(none, fail), 503}, {"new", add, saved(eventRows(bson.M{"assetOwnerUserId": "v"}), none, none, ok, none), 200},
		{"retained", add, []bson.D{old, none, none, ok, old, none, none, none, ok, none}, 200},
		{"end", q, saved(old, none, none, none, none, none, none, none, ok, none), 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			steps := tc.steps
			if tc.name != "permission" {
				steps = append(append(eventPermission(true), eventPermission(true)...), steps...)
			}
			db := testdb.Offline(t, steps...)
			result, code := resourceChanges(db.DB, tc.name).Replace(ctx, user, tc.q)
			if code != tc.code || len(db.Commands) != len(steps) || code == 200 && result == nil {
				t.Fatal(code, len(db.Commands), len(steps))
			}
			if tc.name == "new" && !slices.Equal(result.AssetAssignmentIDs["Transport"], []string{"car"}) {
				t.Fatal(result)
			}
			if tc.name == "retained" && db.Commands[11].Lookup("updates", "0", "u", "$set", "syncKey").StringValue() != "sync" {
				t.Fatal("sync key")
			}
		})
	}
}
