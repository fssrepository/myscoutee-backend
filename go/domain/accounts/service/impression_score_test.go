package service

import (
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"testing"
)

func TestImpressionScoreProfile(t *testing.T) {
	db := testdb.Offline(t, testdb.Rows("feedbackAnswers"))
	u := bson.M{"userId": "a", "impressionScore": int32(27)}
	got, err := impressions(t.Context(), db.DB, u)
	if err != nil || got["score"] != 27 || len(db.Commands) != 1 {
		t.Fatal(got, err)
	}
	if _, ok := storedImpressions(bson.M{"score": float64(999)})["score"]; ok {
		t.Fatal("the profile editor must not award points")
	}
	menu := bson.M{}
	before := realtimeCursor(u, menu, "", "")
	u["impressionScore"] = 28
	if before == realtimeCursor(u, menu, before, "") {
		t.Fatal("score change did not reach the existing poll")
	}
}
