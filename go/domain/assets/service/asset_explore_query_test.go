package service

import (
	"slices"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/assets/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func assetDistinct(ids ...string) bson.D {
	return bson.D{{Key: "ok", Value: 1}, {Key: "values", Value: ids}}
}
func TestExploreAssets(t *testing.T) {
	fail, empty, hidden := testdb.Failure(), assetRows(), assetDistinct("blocked")
	u := bson.M{"userId": "v", "affinity": 5}
	workspace := bson.M{"userId": "p", "accountUserId": "v"}
	q := dto.AssetExploreQuery{Type: "Supplies", Category: " x "}
	friends := assetRows(bson.M{"leftUserId": "v", "rightUserId": "f"})
	rows := assetRows(bson.M{}, bson.M{"assetId": "a", "affinity": 1}, bson.M{"assetId": "b", "affinity": 4}, bson.M{"assetId": "c", "boost": -1})
	for _, user := range []bson.M{u, {"userId": "v"}} {
		db := testdb.Offline(t, hidden, friends, rows, empty, empty)
		got, err := QueryVisibleAssets(t.Context(), db.DB, user, q)
		if err != nil || len(got) != 3 || got[0].ID != "b" || got[2].ID != "c" {
			t.Fatal(got, err)
		}
		filter := db.Commands[2].Lookup("filter").Document()
		if filter.Lookup("category").StringValue() != "x" || filter.Lookup("$or", "1", "ownerUserId", "$in", "0").StringValue() != "f" {
			t.Fatal(filter)
		}
	}
	for _, tc := range []struct {
		user  bson.M
		steps []bson.D
		fail  bool
	}{
		{nil, nil, false}, {workspace, []bson.D{empty}, false}, {workspace, []bson.D{fail}, true}, {u, []bson.D{fail}, true}, {u, []bson.D{hidden, fail}, true}, {u, []bson.D{hidden, empty, fail}, true}, {u, []bson.D{hidden, empty, rows, fail}, true},
		{u, []bson.D{hidden, empty, assetRows(bson.M{"assetId": "a", "pricing": bson.M{"basePrice": "bad"}}), empty, empty}, true},
	} {
		if _, err := QueryVisibleAssets(t.Context(), testdb.Offline(t, tc.steps...).DB, tc.user, q); (err != nil) != tc.fail {
			t.Fatal(tc, err)
		}
	}
}

func TestExplorePage(t *testing.T) {
	u := bson.M{"userId": "v"}
	fail, empty, hidden := testdb.Failure(), assetRows(), assetDistinct("b")
	facet := assetRows(bson.M{"metadata": bson.A{bson.M{"total": 7}}, "items": bson.A{bson.M{"assetId": "a"}}})
	q := dto.AssetExploreQuery{Type: "Supplies", StartAtISO: "start", EndAtISO: "end", PageSize: new(2), Page: new(2)}
	if page, err := QueryVisibleAssetsPage(t.Context(), nil, u, dto.AssetExploreQuery{}); err != nil || page.Total != 0 {
		t.Fatal(page, err)
	}
	for _, steps := range [][]bson.D{{fail}, {hidden, empty, fail}, {hidden, empty, assetRows(bson.M{"metadata": 1})}, {hidden, empty, facet, fail}} {
		if _, err := QueryVisibleAssetsPage(t.Context(), testdb.Offline(t, steps...).DB, u, q); err == nil {
			t.Fatal(steps)
		}
	}
	db := testdb.Offline(t, hidden, empty, facet, empty, empty, empty)
	page, err := QueryVisibleAssetsPage(t.Context(), db.DB, u, q)
	if err != nil || page.Total != 7 || *page.NextCursor != "5" || len(page.Items) != 1 || page.Items[0].ID != "a" {
		t.Fatal(page, err)
	}
	q.EndAtISO = ""
	q.Page = nil
	if _, err := QueryVisibleAssetsPage(t.Context(), testdb.Offline(t, hidden, empty, empty).DB, u, q); err != nil {
		t.Fatal(err)
	}
	q.Cursor = "2"
	q.PageSize = nil
	for _, reply := range []bson.D{empty, assetRows(bson.M{})} {
		if page, err := QueryVisibleAssetsPage(t.Context(), testdb.Offline(t, hidden, empty, reply).DB, u, q); err != nil || page.NextCursor != nil {
			t.Fatal(page, err)
		}
	}
}

func TestOccupancy(t *testing.T) {
	q := dto.AssetAvailabilityQuery{}
	for _, pair := range [][2]string{{"", "a"}, {"o", ""}} {
		if page, err := LoadOccupancy(t.Context(), nil, pair[0], pair[1], q); err != nil || len(page.Items) > 0 {
			t.Fatal(page, err)
		}
	}
	request := func(id string) bson.M {
		return bson.M{"_id": id, "booking": bson.M{"eventId": id, "startAtIso": "2099-01-01T10:00:00Z"}}
	}
	requests := assetRows(request("a"), request("b"), request("c"), request(""))
	events := assetRows(bson.M{"sourceId": "a", "workspaceGroupId": "g"}, bson.M{"sourceId": "b", "workspaceGroupId": "h"}, bson.M{"sourceId": "c"})
	groups := assetRows(bson.M{"_id": "g", "name": "Group"})
	fail := testdb.Failure()
	for _, steps := range [][]bson.D{{fail}, {requests, fail}, {requests, events, fail}} {
		if _, err := LoadOccupancy(t.Context(), testdb.Offline(t, steps...).DB, "o", "a", q); err == nil {
			t.Fatal(steps)
		}
	}
	for _, steps := range [][]bson.D{{requests, assetRows()}, {requests, events, groups}} {
		page, err := LoadOccupancy(t.Context(), testdb.Offline(t, steps...).DB, "o", "a", q)
		if err != nil || len(page.Items) != 4 {
			t.Fatal(page, err)
		}
		for _, r := range page.Items {
			if (r.WorkspaceGroupName != nil) != (len(steps) == 3 && r.EventID != nil && *r.EventID == "a") {
				t.Fatal(r)
			}
		}
	}
	if _, err := LoadOccupancyStats(t.Context(), testdb.Offline(t, fail).DB, "o", "a", q); err == nil {
		t.Fatal("expected query error")
	}
	if _, err := LoadOccupancyStats(t.Context(), testdb.Offline(t, assetRows()).DB, "o", "a", q); err != nil {
		t.Fatal(err)
	}
}

func TestAssignableAndReferenced(t *testing.T) {
	user := bson.M{"userId": "profile", "accountUserId": "account"}
	ids := []string{"a", "b"}
	empty, fail := assetRows(), testdb.Failure()
	rows := assetRows(bson.M{"assetId": "a", "status": "UR"}, bson.M{"assetId": "b", "status": "A"}, bson.M{"assetId": "t", "status": "T"})
	for _, tc := range []struct {
		u          bson.M
		owner, sub string
		ids        []string
	}{{nil, "e", "s", ids}, {user, "", "s", ids}, {user, "e", "", ids}, {user, "e", "s", nil}} {
		if got, err := AssignableAssetDetails(t.Context(), nil, tc.u, tc.owner, tc.sub, tc.ids); err != nil || len(got) != 0 {
			t.Fatal(got, err)
		}
	}
	steps := []bson.D{assetRows(bson.M{"assetId": "a"}), assetRows(bson.M{"ownerId": "b"}), rows, empty, empty}
	for i := range steps {
		trial := append(slices.Clone(steps[:i]), fail)
		if _, err := AssignableAssetDetails(t.Context(), testdb.Offline(t, trial...).DB, user, "e", "s", ids); err == nil {
			t.Fatal(i)
		}
	}
	db := testdb.Offline(t, steps...)
	got, err := AssignableAssetDetails(t.Context(), db.DB, user, "e", "s", ids)
	if err != nil || len(got) != 1 || got[0].ID != "b" || db.Commands[0].Lookup("filter", "userId").StringValue() != "profile" || db.Commands[1].Lookup("filter", "userId").StringValue() != "account" {
		t.Fatal(got, err)
	}
	for _, tc := range []struct {
		user string
		ids  []string
		want int
	}{{"", ids, 0}, {"u", nil, 0}, {"u", ids, 2}} {
		got, err := ReferencedAssetDetails(t.Context(), testdb.Offline(t, rows, empty, empty).DB, tc.user, tc.ids)
		if err != nil || len(got) != tc.want {
			t.Fatal(got, err)
		}
	}
	if _, err := ReferencedAssetDetails(t.Context(), testdb.Offline(t, assetRows(bson.M{"pricing": bson.M{"basePrice": "bad"}})).DB, "u", ids); err == nil {
		t.Fatal("invalid price")
	}
}
