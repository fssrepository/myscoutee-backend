package service

import (
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"reflect"
	"slices"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestAssetRequestsRespectEventSlotAndGroupScope(t *testing.T) {
	for _, tc := range []struct {
		owner, booked, sub string
		want               bool
	}{
		{"event", "event", "stage", true}, {"event:slot:evening", "event", "stage", true},
		{"event:stage:group1", "event", "stage", false}, {"event:stage:group1", "event:stage:group2", "stage", false},
		{"event:stage:group1", "event:stage:group1", "stage", true}, {"event", "event", "other", false},
		{"event", "", "stage", false}, {"", "event", "stage", false},
	} {
		r := bson.M{"booking": bson.M{"eventId": tc.booked, "subEventId": tc.sub}}
		if ScopedAssetRequest(r, tc.owner, "stage") != tc.want {
			t.Error(tc)
		}
	}
	if AuthorizationEventID("event:slot:evening:stage:group1", "stage") != "event" {
		t.Fatal("wrong authorization parent")
	}
}

func TestAssetFilteringRemovesSettingsAndContributionsTogether(t *testing.T) {
	record := bson.M{
		"assetAssignmentIds":                 bson.M{"Supplies": bson.A{"shared", "private", "shared"}, "Transport": bson.A{"private"}},
		"assetSettingsByType":                bson.M{"Supplies": bson.M{"shared": bson.M{"quantity": 1}, "settings-only": bson.M{}}},
		"supplyContributionEntriesByAssetId": bson.M{"shared": bson.A{bson.M{"quantity": 1}}, "contribution-only": bson.A{bson.M{"quantity": 2}}},
	}
	ids := ReferencedAssetIDs(record)
	slices.Sort(ids)
	if !slices.Equal(ids, []string{"contribution-only", "private", "settings-only", "shared"}) {
		t.Fatal(ids)
	}
	filterResourceAssets(record, func(id string) bool { return id == "shared" })
	if ids := ReferencedAssetIDs(record); !slices.Equal(ids, []string{"shared"}) {
		t.Fatal(ids)
	}
	if !reflect.DeepEqual(record["assetAssignmentIds"], bson.M{"Supplies": bson.A{"shared"}}) {
		t.Fatal(record)
	}
	filterResourceAssets(record, func(string) bool { return false })
	if ids := ReferencedAssetIDs(record); len(ids) != 0 {
		t.Fatal(ids)
	}
}

func TestResourceMetricsDeduplicateRequestsAndExcludeOrganizerOnly(t *testing.T) {
	request := func(id, user, status, sub string) bson.M {
		return bson.M{"id": id, "userId": user, "status": status, "booking": bson.M{"eventId": "event", "subEventId": sub}}
	}
	record := bson.M{"ownerId": "event", "subEventId": "stage",
		"assetAssignmentIds":  bson.M{"Transport": bson.A{"bus", "bus"}},
		"assetSettingsByType": bson.M{"Transport": bson.M{"bus": bson.M{"capacityMin": 2, "capacityMax": 99, "quantity": 2, "addedByUserId": "owner"}}},
	}
	bus := bson.M{"ownerUserId": "owner", "capacityTotal": 5, "requests": bson.A{
		request("a", "u", "pending", "stage"), request("a", "u", "accepted", "stage"),
		request("b", "v", "pending", "stage"), request("c", "organizer", "accepted", "stage"),
		request("d", "other", "accepted", "elsewhere"), request("e", "x", "declined", "stage"),
	}}
	excluded := map[[2]string]bool{{"bus", "organizer"}: true}
	for _, tc := range []struct {
		released string
		accepted int
	}{{"", 2}, {"2026-03-04", 1}} {
		bus["ownerReleasedAtIso"] = tc.released
		m := resourceMetrics(record, map[string]bson.M{"bus": bus}, excluded)
		if !reflect.DeepEqual(m["Transport"], bson.M{"accepted": tc.accepted, "pending": 1, "capacityMin": 2, "capacityMax": 10}) {
			t.Error(m)
		}
	}
}

func TestAggregateSharedSuppliesCountEachContributionOnce(t *testing.T) {
	row := func(quantity int, unique string) bson.M {
		record := bson.M{"assetAssignmentIds": bson.M{"Supplies": bson.A{"tent"}},
			"assetSettingsByType":                bson.M{"Supplies": bson.M{"tent": bson.M{"capacityMin": 2, "capacityMax": 3, "quantity": quantity}}},
			"supplyContributionEntriesByAssetId": bson.M{"tent": bson.A{bson.M{"id": "shared", "quantity": 2}, bson.M{"id": unique, "quantity": 1}}},
		}
		record["resourceMetricsByType"] = resourceMetrics(record, nil, nil)
		return record
	}
	totals := aggregateResourceMetrics([]bson.M{row(1, "a"), row(2, "b")})
	if !reflect.DeepEqual(totals["Supplies"], bson.M{"accepted": 4, "pending": 0, "capacityMin": 2, "capacityMax": 6}) {
		t.Fatal(totals)
	}
}

func TestSupplyEntriesProjectOneLiteralAssetAndPreserveTies(t *testing.T) {
	db := testdb.Offline(t, testdb.Rows("activityResources", bson.M{"entries": bson.A{bson.M{"userId": "a", "addedAtIso": "2026-03-01"}, bson.M{"userId": "b", "addedAtIso": "2026-03-02"}}}, bson.M{"entries": bson.A{bson.M{"userId": "c", "addedAtIso": "2026-03-02"}}}, bson.M{}))
	rows, err := supplyEntries(t.Context(), db.DB, "e", "sub", "$item.bulk")
	if err != nil || len(rows) != 3 || rows[0]["userId"] != "b" || rows[1]["userId"] != "c" || rows[2]["userId"] != "a" {
		t.Fatal(rows, err)
	}
	cmd := db.Commands[0]
	if cmd.Lookup("projection", "entries", "$getField", "field", "$literal").StringValue() != "$item.bulk" || cmd.Lookup("filter", "subEventId").StringValue() != "sub" {
		t.Fatal(cmd)
	}
}
