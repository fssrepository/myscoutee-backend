package service

import (
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"testing"
	"time"
)

func TestImpressionScores(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	event := bson.M{"sourceId": "e", "status": "I", "endAtIso": "2026-12-28T10:00:00Z", "creatorUserId": "host", "acceptedMemberUserIds": bson.A{"host", "a", "b", "a"}}
	events := []bson.M{event, event}
	for _, extra := range []bson.M{{"cancelledAtIso": "now"}, {"status": "DR"}, {"generated": true}, {"endAtIso": "2026-12-28T10:01:00Z"}} {
		extra["sourceId"], extra["creatorUserId"] = "other", "host"
		if extra["endAtIso"] == nil {
			extra["endAtIso"] = event["endAtIso"]
		}
		events = append(events, extra)
	}
	answer := func(from, to, val string) bson.M {
		return bson.M{"viewerUserId": from, "targetUserId": to, "eventId": "e", "primaryValue": val}
	}
	answers := []bson.M{answer("a", "host", "excellent"), answer("a", "b", "great"), answer("b", "host", "needs-work"), answer("a", "a", "great"), answer("b", "a", "unknown")}
	ids := []string{"host", "a", "b", "absent"}
	scores := impressionScores(ids, events, answers, now)
	if scores["host"] != 4 || scores["a"] != 3 || scores["b"] != 6 || scores["absent"] != 0 {
		t.Fatal(scores)
	}
	answers[0]["primaryValue"] = "mixed"
	if impressionScores(ids, events, answers, now)["host"] != 3 {
		t.Fatal("edited feedback should replace its previous value")
	}
}

func TestImpressionScoreWrite(t *testing.T) {
	db := testdb.Offline(t, testdb.Rows("events", bson.M{"sourceId": "e", "endAtIso": "2024-01-01T10:00:00Z", "creatorUserId": "host"}), testdb.Rows("feedbackAnswers"), testdb.Written(1))
	if err := refreshImpressionScores(t.Context(), db.DB, []string{"host", "host"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	write := db.Commands[2]
	if write.Lookup("update").StringValue() != "users" || write.Lookup("updates", "0", "u", "$set", "impressionScore").AsInt64() != 2 {
		t.Fatal(write)
	}
}
