package service

import (
	"slices"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func resourceFixture() bson.M {
	return bson.M{"_id": "r", "ownerId": "e", "subEventId": "main-event:e", "assetOwnerUserId": "u", "assetAssignmentIds": bson.M{"Transport": bson.A{"car"}}, "assetSettingsByType": bson.M{"Transport": bson.M{"car": bson.M{"addedByUserId": "u", "capacityMax": 2}}}}
}
func TestResourceDetailsAndMetrics(t *testing.T) {
	ctx := t.Context()
	none, fail := eventRows(), testdb.Failure()
	if ScopedAssetRequest(bson.M{"booking": bson.M{"eventId": "e"}}, "e", "") || ScopedAssetRequest(bson.M{"booking": bson.M{"eventId": "e:s:g", "subEventId": "s"}}, "e", "s") {
		t.Fatal("wrong scope")
	}
	r := resourceFixture()
	r["supplyContributionEntriesByAssetId"] = bson.M{"car": bson.A{}}
	resourceMap(resourceMap(r, "assetSettingsByType"), "Transport")["nil"] = nil
	filterResourceAssets(r, func(string) bool { return true })
	if !slices.Equal(ReferencedAssetIDs(r), []string{"car"}) {
		t.Fatal(r)
	}
	if _, _, err := resourceDetails(ctx, testdb.Offline(t, none, fail).DB, []string{"car"}); err == nil {
		t.Fatal("members")
	}
	request := func(uid string) bson.M {
		return bson.M{"userId": uid, "status": "accepted", "booking": bson.M{"eventId": "e", "subEventId": "main-event:e"}}
	}
	db := testdb.Offline(t, eventRows(bson.M{"assetId": "hidden", "status": "D"}, bson.M{"assetId": "car", "ownerUserId": "u", "requests": bson.A{request(""), request("u"), request("u")}}), eventRows(bson.M{"ownerId": "car", "userId": "v"}))
	cards, excluded, err := resourceDetails(ctx, db.DB, []string{"car", "hidden"})
	if err != nil || len(cards) != 1 || !excluded[[2]string{"car", "v"}] {
		t.Fatal(cards, excluded, err)
	}
	if m := resourceMap(resourceMetrics(r, cards, excluded), "Transport"); m["accepted"] != 1 || m["capacityMax"] != 2 {
		t.Fatal(m)
	}
	delete(cards["car"], "requests")
	excluded[[2]string{"car", "u"}] = true
	if m := resourceMap(resourceMetrics(r, cards, excluded), "Transport"); m["accepted"] != 0 {
		t.Fatal(m)
	}
	delete(r, "assetSettingsByType")
	r["supplyContributionEntriesByAssetId"] = bson.M{"": bson.A{bson.M{}}, "car": bson.A{"bad"}}
	if m := resourceMap(aggregateResourceMetrics([]bson.M{r}), "Transport"); m["capacityMax"] != 0 {
		t.Fatal(m)
	}
}
func TestResourceCounters(t *testing.T) {
	ctx := t.Context()
	none, fail, ok := eventRows(), testdb.Failure(), testdb.Written(1)
	for _, scope := range [][2]string{{"", "s"}, {"e", ""}, {"e:slot:t", "s"}, {"e:group:1", "s"}} {
		if m, err := updateResourceCounters(ctx, nil, scope[0], scope[1]); m != nil || err != nil {
			t.Fatal(scope, m, err)
		}
	}
	docs := eventRows(bson.M{}, bson.M{"subEvents": bson.A{"bad", bson.M{"id": "s", "optional": true}, bson.M{"groupsPending": 2}}}, bson.M{"subEvents": bson.A{}})
	records := eventRows(bson.M{"resourceMetricsByType": bson.M{"Transport": bson.M{"pending": 3}}})
	for _, tc := range []struct {
		name, sub string
		steps     []bson.D
		fail      bool
	}{
		{"records", "s", []bson.D{fail}, true}, {"members", "s", []bson.D{none, fail}, true}, {"events", "s", []bson.D{none, none, fail}, true}, {"write", "s", []bson.D{none, none, docs, fail}, true},
		{"empty", "s", []bson.D{none, none, none}, false}, {"stage", "s", []bson.D{records, none, docs, ok, ok, none}, false},
		{"main", "main-event:e", []bson.D{records, docs, testdb.Written(0), testdb.Written(0)}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			totals, err := updateResourceCounters(ctx, db.DB, "e", tc.sub)
			if (err != nil) != tc.fail || len(db.Commands) != len(tc.steps) || tc.name == "empty" && totals != nil {
				t.Fatal(totals, err, len(db.Commands))
			}
			if tc.name == "stage" && db.Commands[3].Lookup("updates", "0", "u", "$set", "subEvents.1.carsPending").AsInt64() != 3 || tc.name == "main" && db.Commands[2].Lookup("updates", "0", "u", "$set", "activity").AsInt64() != 5 {
				t.Fatal(db.Commands)
			}
		})
	}
	for i, steps := range [][]bson.D{{fail}, {none, none, fail}, {none, none, none, none, ok, none}} {
		db := testdb.Offline(t, steps...)
		if err := RefreshResourceProjections(ctx, db.DB, [][2]string{{"e", "main-event:e"}}); (err == nil) != (i == 2) || len(db.Commands) != len(steps) {
			t.Fatal(i, err, len(db.Commands))
		}
	}
}
func TestGroupMetricReaders(t *testing.T) {
	runtime := bson.M{}
	if updateGroupMetrics(runtime, "g", "owner", "", "now", nil, false) {
		t.Fatal("missing owner")
	}
	m := bson.M{"Transport": bson.M{"pending": 2}}
	updateGroupMetrics(runtime, "g", "owner", "u", "now", m, true)
	readers := resourceMap(runtime, "groupResourceReadAtByUserId")
	group := resourceMap(readers, "g")
	if resourceMap(group, "u")["Transport"] != "now" {
		t.Fatal(runtime)
	}
	group["v"] = bson.M{"Supplies": "keep", "Transport": "old"}
	updateGroupMetrics(runtime, "g", "owner", "u", "later", m, true)
	if resourceMap(group, "u")["Transport"] != "now" {
		t.Fatal("repeat reset read time")
	}
	updateGroupMetrics(runtime, "g", "next", "", "later", m, true)
	if group["u"] != nil || resourceMap(group, "v")["Supplies"] != "keep" || resourceMap(group, "v")["Transport"] != nil {
		t.Fatal(runtime)
	}
	updateGroupMetrics(runtime, "g", "owner", "u", "later", nil, true)
	delete(group, "v")
	updateGroupMetrics(runtime, "g", "next", "u", "later", nil, false)
	if readers["g"] != nil || resourceMap(runtime, "groupResourceMetricsByAssetOwnerId")["g"] != nil {
		t.Fatal(runtime)
	}
}
func TestPersistGroupMetrics(t *testing.T) {
	ctx := t.Context()
	for _, scope := range [][3]string{{"e::g", "", "u"}, {":s:g", "s", "u"}, {"e:s:", "s", "u"}, {"e:s:g", "s", ""}} {
		if m, err := persistGroupMetrics(ctx, nil, bson.M{"ownerId": scope[0], "subEventId": scope[1], "assetOwnerUserId": scope[2]}, "u", "now", false); m != nil || err != nil {
			t.Fatal(scope, m, err)
		}
	}
	none, fail, ok, miss := eventRows(), testdb.Failure(), testdb.Written(1), testdb.Written(0)
	prev := eventRows(bson.M{"_id": "s", "syncKey": "k", "groupResourceMetricsByAssetOwnerId": bson.M{"g": bson.M{"u": bson.M{"Transport": bson.M{"pending": 1}}}}})
	for _, tc := range []struct {
		name   string
		remove bool
		steps  []bson.D
		fail   bool
	}{
		{"absent", true, []bson.D{none}, false}, {"no metrics", true, []bson.D{eventRows(bson.M{})}, false}, {"lookup", false, []bson.D{fail}, true},
		{"insert", false, []bson.D{none, fail}, true}, {"update", false, []bson.D{prev, fail}, true},
		{"delete", true, []bson.D{prev, ok, none, none, none}, false}, {"retry", false, []bson.D{none, testdb.DuplicateKey(), prev, miss, prev, ok, none, none, none}, false},
		{"inserted", false, []bson.D{none, ok, none, none, none}, false}, {"exhausted", false, []bson.D{prev, miss, prev, miss, prev, miss}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := bson.M{"ownerId": "e:s:g", "subEventId": "s", "assetOwnerUserId": "u", "resourceMetricsByType": bson.M{"Transport": bson.M{"pending": 2}}}
			if tc.remove {
				r["status"] = "D"
			}
			db := testdb.Offline(t, tc.steps...)
			m, err := persistGroupMetrics(ctx, db.DB, r, "u", "now", true)
			if (err != nil) != tc.fail || len(db.Commands) != len(tc.steps) || tc.remove && m != nil || !tc.remove && err == nil && resourceMap(m, "Transport")["pending"] != 2 {
				t.Fatal(m, err, len(db.Commands))
			}
		})
	}
}
func TestResourceSnapshots(t *testing.T) {
	ctx := t.Context()
	none, fail, ok := eventRows(), testdb.Failure(), testdb.Written(1)
	if RefreshResourceMetricsForScope(ctx, nil, "", "s", "u") != nil || RefreshResourceMetricsForScope(ctx, nil, "e", "", "u") != nil {
		t.Fatal("empty scope")
	}
	for i, steps := range [][]bson.D{{fail}, {eventRows(resourceFixture()), fail}, {eventRows(resourceFixture()), none, none, ok, none, none}} {
		db := testdb.Offline(t, steps...)
		if err := RefreshResourceMetricsForScope(ctx, db.DB, "e", "main-event:e", "u"); (err == nil) != (i == 2) || len(db.Commands) != len(steps) {
			t.Fatal(i, err, db.Commands)
		}
	}
	for i, steps := range [][]bson.D{{fail}, {testdb.Written(0)}, {ok}} {
		r := resourceFixture()
		db := testdb.Offline(t, steps...)
		if _, err := writeResourceSnapshot(ctx, db.DB, r, nil, "u", "now", true, false); (err == nil) != (i == 2) {
			t.Fatal(i, err)
		}
	}
	if _, err := writeResourceSnapshot(ctx, testdb.Offline(t, fail).DB, bson.M{}, nil, "u", "now", false, true); err == nil {
		t.Fatal("insert")
	}
	if assignmentManager(nil, "", "u") || assignmentManager(nil, "x", "") || RemoveCancelledBorrowAssignment(ctx, nil, "e", "s", "", "u", "u") != nil || RemoveCancelledBorrowAssignment(ctx, nil, "e", "s", "a", "", "u") != nil {
		t.Fatal("blank ids")
	}
	other := resourceFixture()
	resourceMap(other, "assetAssignmentIds")["Transport"] = bson.A{"car", "bus"}
	for i, steps := range [][]bson.D{{fail}, {eventRows(resourceFixture()), fail}, {eventRows(bson.M{}, resourceFixture(), other), ok, eventRows(bson.M{"assetId": "bus"}), none, ok}} {
		db := testdb.Offline(t, steps...)
		if err := RemoveCancelledBorrowAssignment(ctx, db.DB, "e", "s", "car", "u", "actor"); (err == nil) != (i == 2) || len(db.Commands) != len(steps) {
			t.Fatal(i, err, len(db.Commands))
		}
		if i == 2 && db.Commands[1].Lookup("updates", "0", "u", "$set", "status").StringValue() != "D" {
			t.Fatal(db.Commands)
		}
	}
	if r, err := EventResourceRecords(ctx, nil, ""); err != nil || r != nil {
		t.Fatal(r, err)
	}
	db := testdb.Offline(t, eventRows(resourceFixture()))
	if r, err := EventResourceRecords(ctx, db.DB, "e"); err != nil || len(r) != 1 {
		t.Fatal(r, err)
	}
}

func TestAssignedManagerIsNotAnAutomaticPassenger(t *testing.T) {
	record := resourceFixture()
	cards := map[string]bson.M{"car": {"ownerUserId": "other"}}
	if assignmentManager(record, "car", "other") || resourceMap(resourceMetrics(record, cards, nil), "Transport")["accepted"] != 0 {
		t.Fatal(record)
	}
	if removed, ok := assignmentRemovals(record, resourceMap(record, "assetAssignmentIds"), nil); !ok || len(removed) != 0 {
		t.Fatal(removed, ok)
	}
}
