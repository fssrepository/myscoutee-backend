package service

import (
	"github.com/fssrepository/myscoutee-backend/go/domain/community/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"testing"
)

func offerProfile(id string, lat float64) bson.M {
	return bson.M{"accountUserId": id, "userId": "p-" + id, "name": id, "languages": bson.A{"en"}, "locationCoordinates": bson.M{"latitude": lat, "longitude": 1.0}}
}
func offerRow(id, owner string) bson.M {
	return bson.M{"_id": id, "title": "Music", "description": "Class", "ownerAccountId": owner, "version": int64(1), "status": "published"}
}

func TestOfferingDetailAndMetadata(t *testing.T) {
	ctx := t.Context()
	fail, none, offer := testdb.Failure(), communityRows(), communityRows(offerRow("s", "owner"))
	ids := []string{"s"}
	if v, err := VisibleOfferingMetadata(ctx, nil, "v", nil); err != nil || len(v) != 0 {
		t.Fatal(v, err)
	}
	if _, err := VisibleOfferingMetadata(ctx, testdb.Offline(t, fail).DB, "v", ids); err == nil {
		t.Fatal("lookup failure lost")
	}
	if v, err := VisibleOfferingMetadata(ctx, testdb.Offline(t, offer).DB, "v", ids); err != nil || v["s"]["title"] != "Music" {
		t.Fatal(v, err)
	}
	viewer, owner := offerProfile("v", 1), offerProfile("owner", 2)
	owner["images"] = bson.A{"image"}
	users := communityRows(viewer, owner)
	inactive := communityRows(viewer, bson.M{"accountUserId": "owner", "profileStatus": "blocked"})
	ratings := communityRows(bson.M{"relatedUserId": "p-owner", "scoreGiven": 4.5})
	for _, tc := range []struct {
		steps []bson.D
		want  int
	}{
		{[]bson.D{fail}, 503}, {[]bson.D{none}, 404}, {[]bson.D{offer, fail}, 503}, {[]bson.D{offer, none}, 404},
		{[]bson.D{offer, communityRows(viewer)}, 404}, {[]bson.D{offer, inactive}, 404}, {[]bson.D{offer, users, fail}, 503}, {[]bson.D{offer, users, ratings}, 200},
	} {
		got, s := OfferingDetail(ctx, testdb.Offline(t, tc.steps...).DB, "v", "s")
		if s != tc.want || s == 200 && (got["viewerRating"] != 4.5 || got["ownerAvatarUrl"] != "image" || got["distanceKm"] != 111.2) {
			t.Fatal(got, s)
		}
	}
	owner["images"] = bson.A{}
	got, s := OfferingDetail(ctx, testdb.Offline(t, offer, communityRows(owner), none).DB, "owner", "s")
	if s != 200 || got["ownerAvatarUrl"] != nil || got["canManage"] != true {
		t.Fatal(got, s)
	}
}

func TestOfferingPageValidation(t *testing.T) {
	for _, q := range []OfferingQuery{
		{Cursor: "-1"}, {ServiceIDs: make([]string, 101)}, {Scope: "other"}, {Scope: "all", Status: "bad"},
		{Scope: "all", Status: "published", MaxDistanceKm: new(0.)}, {Scope: "own", Status: "draft", MaxDistanceKm: new(20001.)},
	} {
		if _, s := OfferingsPage(t.Context(), nil, "v", q); s != 400 {
			t.Fatal(q, s)
		}
	}
	fail, none := testdb.Failure(), communityRows()
	rows, users := communityRows(offerRow("s", "v")), communityRows(offerProfile("v", 1))
	for _, tc := range []struct {
		steps []bson.D
		want  int
	}{
		{[]bson.D{fail}, 503}, {[]bson.D{rows, fail}, 503}, {[]bson.D{rows, none}, 404},
		{[]bson.D{rows, users, fail}, 503}, {[]bson.D{rows, users, rows, fail}, 503},
	} {
		if _, s := OfferingsPage(t.Context(), testdb.Offline(t, tc.steps...).DB, "v", OfferingQuery{Scope: "all", Status: "published"}); s != tc.want {
			t.Fatal(s)
		}
	}
}

func TestDiscoveryWindow(t *testing.T) {
	a, b, c := offerRow("a", "far"), offerRow("b", "near"), offerRow("c", "near")
	limit, lang := offerRow("limit", "far"), offerRow("lang", "near")
	limit["maxDistanceKm"], lang["languages"] = 1., bson.A{"hu"}
	b["maxDistanceKm"], b["languages"] = 200., bson.A{"en"}
	rejected := offerRow("r", "near")
	rejected["title"] = "Other"
	candidates := communityRows(bson.M{}, bson.M{"_id": "t"}, bson.M{"_id": "d", "title": "Music"}, rejected, a, b, c, limit, lang, offerRow("d", "gone"), offerRow("e", "distant"))
	users := communityRows(offerProfile("v", 1), offerProfile("near", 2), offerProfile("far", 3), offerProfile("distant", 5))
	db := testdb.Offline(t, candidates, users, communityRows(a, b, c), communityRows())
	q := OfferingQuery{Scope: "discover", Status: "published", Category: "education", Search: " MUSIC ", MaxDistanceKm: new(300.), Size: 2, ServiceIDs: []string{"a", "b", "c", "limit", "lang", "d", "e", "r", "t"}}
	got, s := OfferingsPage(t.Context(), db.DB, "v", q)
	if s != 200 || got["total"] != 3 || got["nextCursor"] != "1" {
		t.Fatal(got, s)
	}
	items := got["items"].([]bson.M)
	for i, id := range []string{"b", "c"} {
		if *items[i]["service"].(dto.ServiceOffering).ID != id {
			t.Fatal(items)
		}
	}
	if db.Commands[0].Lookup("filter", "ownerAccountId", "$ne").StringValue() != "v" || db.Commands[0].Lookup("filter", "category").StringValue() != "education" {
		t.Fatal(db.Commands)
	}
}

func TestOfferingRefreshAndSort(t *testing.T) {
	for _, scope := range []string{"own", "all"} {
		a, b, c := offerRow("a", "v"), offerRow("b", "v"), offerRow("c", "v")
		c["updatedAtIso"] = taskStart
		db := testdb.Offline(t, communityRows(a, b, c), communityRows(bson.M{"accountUserId": "v", "userId": "p"}), communityRows(bson.M{}, c, offerRow("a", "other")), communityRows())
		got, status := OfferingsPage(t.Context(), db.DB, "v", OfferingQuery{Scope: scope, Status: "published", Size: 5})
		if status != 200 || len(got["items"].([]bson.M)) != 1 || got["nextCursor"] != nil {
			t.Fatal(got, status)
		}
		first := db.Commands[2].Lookup("filter", "_id", "$in", "0").StringValue()
		if scope == "own" && first != "c" || scope == "all" && first != "a" {
			t.Fatal(first)
		}
	}
}
