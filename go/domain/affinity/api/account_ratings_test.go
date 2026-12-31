package api

import (
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestAccountRatings(t *testing.T) {
	ctx := t.Context()
	rate := testdb.Rows("userRates", bson.M{"ownerUserId": "me", "relatedUserId": "other", "scoreGiven": 4.5, "eventName": "Hike", "affinityScore": 0.8})
	db := testdb.Offline(t, rate, rate, testdb.Failure())
	if scores, err := ScoresGiven(ctx, db.DB, "me", nil); err != nil || len(scores) != 0 || len(db.Commands) != 0 {
		t.Fatal(scores, err)
	}
	if scores, err := ScoresGiven(ctx, db.DB, "me", []string{"other"}); err != nil || scores["other"] != 4.5 || db.Commands[0].Lookup("filter", "campaignId").Type != bson.TypeNull {
		t.Fatal(scores, err)
	}
	meetings, err := SingleMeetings(ctx, db.DB, "me")
	if err != nil || len(meetings) != 1 || meetings[0].Affinity != 0.8 || meetings[0].EventName != "Hike" || !db.Commands[1].Lookup("filter", "met").Boolean() {
		t.Fatal(meetings, err)
	}
	if _, err := SingleMeetings(ctx, db.DB, "me"); err == nil {
		t.Fatal("query failure lost")
	}
}
