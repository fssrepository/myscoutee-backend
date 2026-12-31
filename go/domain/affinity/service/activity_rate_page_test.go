package service

import (
	"fmt"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/affinity/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func BenchmarkRatePage(b *testing.B) {
	items := make([]dto.RateMenuItem, 10000)
	for i := range items {
		items[i] = dto.RateMenuItem{ID: fmt.Sprintf("id%05d", i*7919%10000), Mode: "individual", Direction: "given", ScoreGiven: 8, HappenedAt: "2026-01-03T01:00:00Z"}
	}
	for _, cursor := range []string{"", `{"id":"id08999"}`} {
		b.Run(fmt.Sprintf("continuation=%t", cursor != ""), func(b *testing.B) {
			q := dto.RateQuery{Mode: "single", Direction: "given", Cursor: &cursor}
			for b.Loop() {
				var result dto.ActivityRatePageResponse
				ratePage(q, items, &result)
				if len(result.Items) != 50 {
					b.Fatal(result.Total)
				}
			}
		})
	}
}

func TestRatePageSummaryReplacesSingleBeforeVisibility(t *testing.T) {
	viewer := bson.M{"userId": "me"}
	single := bson.M{"ownerUserId": "me", "relatedUserId": "a", "mode": "single", "syncKey": "default", "scoreGiven": 6}
	summary := bson.M{"leftUserId": "me", "rightUserId": "a", "rate": bson.M{"ownerUserId": "me", "relatedUserId": "a", "mode": "single", "scoreReceived": 7, "syncKey": "latest"}}
	peer := bson.M{"userId": "a", "name": "Ada"}
	db := testdb.Offline(t, testdb.Rows("userRates", single), testdb.Rows("campaignRatingSummaries", summary), testdb.Rows("users", peer), testdb.Rows("users", peer))
	page, err := QueryRatePage(t.Context(), db.DB, viewer, dto.RateQuery{Mode: "single", Direction: "received"}, func(u bson.M) bson.M { return u })
	if err != nil || page.Total != 1 || page.Items[0].ID != "game-card:me:a" || page.RateCounters.Regular["individual-received"] != 1 || page.RateCounters.Regular["individual-given"] != 0 {
		t.Fatal(page, err)
	}
}

func TestRatePagePeerRemovedBeforePresentation(t *testing.T) {
	row := bson.M{"ownerUserId": "me", "relatedUserId": "a", "mode": "single", "syncKey": "a", "scoreGiven": 6}
	db := testdb.Offline(t, testdb.Rows("userRates", row), testdb.Rows("campaignRatingSummaries"), testdb.Rows("users", bson.M{"userId": "a", "name": "Ada"}), testdb.Rows("users"))
	page, err := QueryRatePage(t.Context(), db.DB, bson.M{"userId": "me"}, dto.RateQuery{Mode: "single", Direction: "given"}, nil)
	if err != nil || page.Total != 1 || len(page.Users) != 0 {
		t.Fatal(page, err)
	}
}

func TestRatePageContinuationOnlyLooksUpSelectedPeers(t *testing.T) {
	row := func(id, peer, date string, given int) bson.M {
		return bson.M{"ownerUserId": "me", "relatedUserId": peer, "mode": "single", "syncKey": id, "scoreGiven": given, "scoreReceived": 10 - given, "createdDate": date}
	}
	peer := bson.M{"userId": "visible", "name": "Ada"}
	db := testdb.Offline(t, testdb.Rows("userRates", row("a", "changed", "2026-03-01", 10), row("a", "changed", "2026-03-02", 0), row("b", "visible", "2026-03-01", 10)), testdb.Rows("campaignRatingSummaries"), testdb.Rows("users", peer), testdb.Rows("users", peer))
	cursor := "{\"id\":\"missing\"}"
	page, err := QueryRatePage(t.Context(), db.DB, bson.M{"userId": "me"}, dto.RateQuery{Cursor: &cursor, Mode: "single", Direction: "given"}, func(u bson.M) bson.M { return u })
	if err != nil || page.Total != 1 || page.Items[0].ID != "b" || page.RateCounters != nil {
		t.Fatal(page, err)
	}
	ids, _ := db.Commands[2].Lookup("filter", "userId", "$in").Array().Values()
	if len(ids) != 1 || ids[0].StringValue() != "visible" {
		t.Fatal(ids)
	}
}

func TestRatePageOrderAndTies(t *testing.T) {
	item := func(id, date string, meters int32, score float64) dto.RateMenuItem {
		return dto.RateMenuItem{ID: id, HappenedAt: date, DistanceMetersExact: &meters, Mode: "individual", Direction: "given", ScoreGiven: score}
	}
	items := []dto.RateMenuItem{item("z", "2026-02-01T10:00:00Z", 5500, 9), item("a", "2026-02-01T10:00:00Z", 5500, 9), item("b", "2026-02-01T11:00:00Z", 4000, 2)}
	for _, tc := range []struct{ sort, inner, want string }{{"distance", "relevant", "baz"}, {"date", "past", "azb"}, {"date", "recent", "baz"}, {"relevance", "relevant", "azb"}} {
		q := dto.RateQuery{Sort: &tc.sort, SecondaryFilter: &tc.inner, Mode: "single", Direction: "given", Limit: new(int32(2))}
		var got string
		for i := 0; i < 2; i++ {
			var out dto.ActivityRatePageResponse
			ratePage(q, items, &out)
			for _, v := range out.Items {
				got += v.ID
			}
			q.Cursor = out.NextCursor
		}
		if got != tc.want || q.Cursor != nil {
			t.Fatal(tc, got)
		}
	}
}

func TestRatePageCombinedOrderAndBridge(t *testing.T) {
	for _, tc := range []struct{ mode, cardMode, social string }{
		{"single", "individual", "friends-in-common"},
		{"pair", "pair", "separated-friends"},
	} {
		items := []dto.RateMenuItem{
			{ID: "older", Mode: tc.cardMode, Direction: "received", HappenedAt: "2026-03-01"},
			{ID: "social", Mode: tc.cardMode, Direction: "received", HappenedAt: "2026-03-02", SocialContext: &tc.social, BridgeUserID: new("bridge")},
			{ID: "newer", Mode: tc.cardMode, Direction: "received", HappenedAt: "2026-03-03"},
			{ID: "other", Mode: tc.cardMode, Direction: "given", HappenedAt: "2026-03-04"},
		}
		q := dto.RateQuery{Mode: tc.mode, Direction: "received", Limit: new(int32(1))}
		for i, want := range []string{"newer", "social", "older"} {
			var page dto.ActivityRatePageResponse
			ratePage(q, items, &page)
			if page.Total != 3 || len(page.Items) != 1 || page.Items[0].ID != want || (page.Items[0].BridgeUserID != nil) != (want == "social") {
				t.Fatal(tc, want, page)
			}
			key := tc.cardMode + "-received"
			if i == 0 && (page.RateCounters.Regular[key] != 2 || page.RateCounters.Social[key] != 1) {
				t.Fatal(page.RateCounters)
			}
			q.Cursor = page.NextCursor
		}
		if q.Cursor != nil {
			t.Fatal("unexpected extra page")
		}
		for _, social := range []bool{false, true} {
			q.SocialBadgeEnabled = &social
			var page dto.ActivityRatePageResponse
			ratePage(q, items, &page)
			if len(page.Items) != 1 || (page.Items[0].ID == "social") != social {
				t.Fatal(social, page)
			}
		}
	}
}
