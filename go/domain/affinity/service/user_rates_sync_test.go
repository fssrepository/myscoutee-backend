package service

import (
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"

	"github.com/fssrepository/myscoutee-backend/go/domain/affinity/dto"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestGameVoteRequiresParticipationButMeetingDoesNot(t *testing.T) {
	single := rateKey{owner: "me", mode: "single", first: "a"}
	pair := rateKey{owner: "me", mode: "pair", first: "a", second: "b"}
	for _, id := range []string{"me", "a", "b"} {
		batch := rateBatch{actor: "me", users: map[string]bson.M{"me": {}, "a": {}, "b": {}}, byKey: map[rateKey]bson.M{}}
		batch.users[id]["gameSettings"] = bson.M{"enabled": false}
		label := "met"
		score := 7.0
		request := dto.UserRateRecord{DisplayDirection: &label, ScoreGiven: &score}
		if row, _ := batch.normalize(request, pair, "pair", "now"); row != nil {
			t.Fatalf("pair accepted with %s disabled", id)
		}
		if id == "b" {
			continue
		}
		if row, _ := batch.normalize(request, single, "single", "now"); row != nil {
			t.Fatalf("vote accepted with %s disabled", id)
		}
		batch.byKey[single] = bson.M{"met": true, "syncKey": "single", "ownerUserId": "me"}
		if row, _ := batch.normalize(request, single, "single", "now"); row == nil || row["scoreGiven"] != score {
			t.Fatal(row)
		}
	}
}

func TestBlockedSuggestionsWrite(t *testing.T) {
	batch := rateBatch{actor: "me", users: map[string]bson.M{"me": {"userId": "me"}, "a": {"userId": "a"}, "b": {"userId": "b", "blockedUserIds": bson.A{"a"}}}, byKey: map[rateKey]bson.M{}}
	request := dto.UserRateRecord{ScoreGiven: new(7.0), SocialContext: new("friends-in-common"), BridgeUserID: new("b")}
	for _, key := range []rateKey{{owner: "me", mode: "single", first: "a"}, {owner: "me", mode: "pair", first: "a", second: "b"}} {
		if row, _ := batch.normalize(request, key, "vote", "now"); row != nil {
			t.Fatal("accepted blocked suggestion")
		}
	}
}

func TestBlockedSuggestionsBeforePage(t *testing.T) {
	for _, direction := range []string{"given", "received"} {
		for _, block := range []bool{true, false} {
			viewer := bson.M{"userId": "me"}
			if block {
				viewer["blockedUserIds"] = bson.A{"hidden"}
			}
			var rows, users []bson.M
			for _, id := range []string{"a", "b", "c", "hidden", "reverse"} {
				u := bson.M{"userId": id, "name": id, "profileStatus": "public"}
				if block && id == "reverse" {
					u["blockedUserIds"] = bson.A{"me"}
				}
				users = append(users, u)
				row := bson.M{"syncKey": id, "mode": "pair", "ownerUserId": "me", "relatedUserId": "a", "secondaryRelatedUserId": id, "scoreGiven": 8, "createdDate": "2026-02-01T10:00:00Z"}
				if id == "a" {
					continue
				}
				if direction == "received" {
					row["aggregated"] = true
					row["relatedUserId"] = "me"
					row["scoreReceived"] = 8
				}
				rows = append(rows, row)
			}
			n := 4
			if block {
				n = 2
			}
			q := dto.RateQuery{Mode: "pair", Direction: direction, Limit: new(int32(1))}
			for i := 0; i < n; i++ {
				db := testdb.Offline(t, testdb.Rows("userRates", rows...), testdb.Rows("campaignRatingSummaries"), testdb.Rows("users", users...), testdb.Rows("users"))
				page, err := QueryRatePage(t.Context(), db.DB, viewer, q, func(u bson.M) bson.M { return u })
				if err != nil || len(page.Items) != 1 || page.Total != n || len(db.Commands) != 4 {
					t.Fatalf("%s total=%d err=%v rows=%+v", direction, page.Total, err, page.Items)
				}
				if i == 0 && page.RateCounters.Regular["pair-"+direction] != n {
					t.Fatal(page.RateCounters)
				}
				if i > 0 && page.RateCounters != nil {
					t.Fatal("counter repeated")
				}
				if block && (page.Items[0].UserID == "reverse" || page.Items[0].UserID == "hidden" || rateText(page.Items[0].SecondaryUserID) == "hidden" || rateText(page.Items[0].SecondaryUserID) == "reverse") {
					t.Fatal("blocked row")
				}
				q.Cursor = page.NextCursor
			}
			if q.Cursor != nil {
				t.Fatal("unexpected next page")
			}
		}
	}
}
