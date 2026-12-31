package service

import (
	"github.com/fssrepository/myscoutee-backend/go/domain/affinity/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"testing"
	"time"
)

func TestRatingDirectionsAndVisibility(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	viewer := bson.M{"userId": "a"}
	for _, tc := range []struct {
		name      string
		row       bson.M
		direction string
	}{
		{"empty", bson.M{}, ""}, {"unrelated", rateSingle("b", "c"), ""}, {"missing", rateSingle("a", ""), ""}, {"self", rateSingle("a", "a"), ""},
		{"aggregate outsider", bson.M{"aggregated": true, "relatedUserId": "b", "secondaryRelatedUserId": "c"}, ""},
		{"already rated", bson.M{"aggregated": true, "relatedUserId": "a", "secondaryRelatedUserId": "c", "ratedUserIds": bson.A{"a"}}, ""},
		{"aggregate reverse", bson.M{"aggregated": true, "relatedUserId": "c", "secondaryRelatedUserId": "a", "bridgeCount": 2}, "received"},
		{"no score", bson.M{"ownerUserId": "a", "relatedUserId": "b"}, ""},
		{"reverse", rateSingle("b", "a"), "mutual"},
		{"no pair owner", ratePair("b", "a"), ""},
		{"future", bson.M{"ownerUserId": "a", "relatedUserId": "b", "met": true, "createdDate": "2099-01-01"}, ""},
		{"met", bson.M{"ownerUserId": "a", "relatedUserId": "b", "met": true, "createdDate": metAt}, "met"},
		{"campaign", bson.M{"ownerUserId": "a", "relatedUserId": "b", "scoreReceived": 7, "campaignId": "c", "distanceMetersExact": 12, "eventName": "Hike"}, "received"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			item, ok := rateItem(tc.row, viewer, now)
			if ok != (tc.direction != "") || ok && item.Direction != tc.direction {
				t.Fatal(item, ok)
			}
			if tc.name == "reverse" && (item.ScoreGiven != 5 || item.ScoreReceived != 8) || tc.name == "met" && item.EventName != "Met" {
				t.Fatal(item)
			}
		})
	}
	for _, tc := range []struct {
		a, b            string
		given, received int
		met, visible    bool
	}{
		{"", "b", 1, 0, false, false}, {"b", "", 1, 0, false, false}, {"b", "b", 1, 0, false, false},
		{"a", "b", 0, 6, false, false}, {"b", "a", 7, 0, false, true}, {"a", "b", 0, 0, false, false}, {"b", "a", 0, 0, true, true},
	} {
		row := ratePair(tc.a, tc.b)
		row["ownerUserId"], row["scoreGiven"], row["scoreReceived"], row["met"], row["socialContext"] = "a", tc.given, tc.received, tc.met, "separated-friends"
		if item, ok := rateItem(row, viewer, now); ok != tc.visible || ok && rateText(item.SocialContext) != "separated-friends" {
			t.Fatal(tc, item, ok)
		}
	}
	oid := bson.NewObjectID()
	for _, id := range []string{"", "a", "b", "c"} {
		row := rateSingle("a", "b")
		row["_id"], row["socialContext"], row["bridgeUserId"] = oid, "friends-in-common", id
		if id == "c" {
			row["bridgeCount"] = 0
		}
		item, ok := rateItem(row, viewer, now)
		if !ok || item.ID != oid.Hex() || (item.BridgeUserID != nil) != (id == "c") {
			t.Fatal(item)
		}
	}
}

func TestRateDomainAndQueries(t *testing.T) {
	matching := rateRows(bson.M{"groupType": "community", "policy": bson.M{"memberMatching": true}})
	if domain, err := rateDomain(t.Context(), testdb.Offline(t, matching).DB, "subgroup"); err != nil || domain != "dating" {
		t.Fatal(domain, err)
	}
	ctx := t.Context()
	fail, none := testdb.Failure(), rateRows()
	for _, tc := range []struct{ group, want string }{{"work", "work"}, {"community", "service-interest"}, {"", "dating"}} {
		found := rateRows(bson.M{"groupType": tc.group})
		if tc.group == "" {
			found = none
		}
		if domain, err := rateDomain(ctx, testdb.Offline(t, found).DB, "g"); err != nil || domain != tc.want {
			t.Fatal(domain, err)
		}
	}
	if rows, err := QueryRates(ctx, nil, nil, ""); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	viewer := bson.M{"userId": "a", "workspaceGroupId": "g"}
	rate := rateSingle("a", "b")
	rate["syncKey"] = "s"
	for _, steps := range [][]bson.D{{fail}, {none, fail}, {none, none, fail}, {rateRows(rate), none, none, fail}} {
		if _, err := QueryRates(ctx, testdb.Offline(t, steps...).DB, viewer, ""); err == nil {
			t.Fatal("lookup failed", len(steps))
		}
	}
	delete(viewer, "workspaceGroupId")
	users := rateRows(bson.M{"userId": "b", "profileStatus": "public", "name": "Name"}, bson.M{"userId": "c", "profileStatus": "public", "name": "Name", "blockedUserIds": bson.A{"b"}})
	old := rateSingle("a", "b")
	old["syncKey"] = "s"
	old["updatedDate"] = "2023-01-01"
	newer := rateSingle("a", "c")
	newer["syncKey"] = "next"
	newer["updatedDate"] = metAt
	invisible := rateSingle("a", "other")
	invisible["syncKey"] = "other"
	pair := ratePair("b", "c")
	pair["syncKey"], pair["ownerUserId"] = "pair", "a"
	bridge := rateSingle("a", "b")
	bridge["syncKey"], bridge["socialContext"], bridge["bridgeUserId"] = "bridge", "friends-in-common", "c"
	own := ratePair("a", "b")
	own["syncKey"], own["ownerUserId"] = "own", "a"
	rows := rateRows(bson.M{}, rateSingle("a", "b"), rate, old, newer, invisible, pair, bridge, own)
	summary := rateRows(bson.M{"leftUserId": "x", "rightUserId": "a", "rate": bson.M{}})
	got, err := QueryRates(ctx, testdb.Offline(t, rows, summary, users).DB, viewer, "")
	if err != nil || len(got) != 3 || got[0].ID != "next" || got[2].HappenedAt != rate["updatedDate"] {
		t.Fatal(got, err)
	}
}

func TestCampaignRatingMerge(t *testing.T) {
	first := rateSingle("a", "b")
	first["scoreReceived"] = 0
	first["ratingSnapshots"] = bson.M{"a": bson.M{"average": 8}}
	latest := rateSingle("a", "b")
	latest["scoreGiven"], latest["updatedDate"] = 0, metAt
	older := rateSingle("a", "b")
	older["updatedDate"] = "2024-01-01"
	users := rateRows(bson.M{"userId": "b", "profileStatus": "public", "name": "Name"})
	db := testdb.Offline(t, rateRows(first, latest, older), users)
	got, err := QueryRates(t.Context(), db.DB, bson.M{"userId": "a"}, "camp")
	if err != nil || len(got) != 1 || got[0].ScoreGiven != 8 || got[0].ScoreReceived != 5 || got[0].RatingSnapshot == nil {
		t.Fatal(got, err)
	}
	merged := campaignItems([]dto.RateMenuItem{{Mode: "pair"}, {Mode: "individual", ScoreReceived: 0, UserID: "b"}}, "a", "camp")
	if len(merged) != 2 || merged[0].Mode != "pair" {
		t.Fatal(merged)
	}
}

func TestRatingPageRangeAndScores(t *testing.T) {
	if _, sort, asc := rateOrder(dto.RateQuery{SortDirection: new("asc")}); sort != "past" || !asc {
		t.Fatal(sort, asc)
	}
	if b := selectedRates(dto.RateQuery{Mode: "unknown"}); b.mode != "" {
		t.Fatal(b)
	}
	q := dto.RateQuery{Mode: "single", Direction: "mutual", Sort: new("relevance"), RangeStartISO: new("2025-01-01"), RangeEndISO: new("2025-01-02")}
	var page dto.ActivityRatePageResponse
	ratePage(q, []dto.RateMenuItem{
		{Mode: "individual", Direction: "given", SocialContext: new("friends-in-common")},
		{Mode: "individual", Direction: "mutual", HappenedAt: "2024-12-31"},
		{Mode: "individual", Direction: "mutual", HappenedAt: "2025-01-02T23:59:59.999Z", ScoreGiven: 6, ScoreReceived: 3},
		{Mode: "individual", Direction: "mutual", HappenedAt: "2025-01-03"},
	}, &page)
	if page.Total != 1 || page.RateCounters.Social["individual-given"] != 1 || rateRelevance(page.Items[0]) != 4 {
		t.Fatal(page)
	}
	for _, g := range []float64{0, 3} {
		if rateRelevance(dto.RateMenuItem{Direction: "mutual", ScoreGiven: g}) != 0 {
			t.Fatal(g)
		}
	}
	row := rateSingle("a", "b")
	row["syncKey"] = "s"
	users := rateRows(bson.M{"userId": "b", "profileStatus": "public", "name": "Name"})
	for _, steps := range [][]bson.D{{testdb.Failure()}, {rateRows(row), rateRows(), users, testdb.Failure()}} {
		if _, err := QueryRatePage(t.Context(), testdb.Offline(t, steps...).DB, bson.M{"userId": "a"}, q, nil); err == nil {
			t.Fatal("error not returned")
		}
	}
}

func TestEmptyRatePage(t *testing.T) {
	db := testdb.Offline(t, rateRows(), rateRows())
	page, err := QueryRatePage(t.Context(), db.DB, bson.M{"userId": "a"}, dto.RateQuery{}, nil)
	if err != nil || page.Total != 0 || len(db.Commands) != 2 {
		t.Fatal(page, err)
	}
}
