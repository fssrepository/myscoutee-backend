package measurement

import (
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/common/measurement"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestVerifyOnlyRequestedAttendancePairs(t *testing.T) {
	source := Attendance(bson.M{"$gte": "start"})
	if source.Collection != "feedbackStates" || source.Filter["submittedAtIso"].(bson.M)["$gte"] != "start" || source.Action != "verified-attendance" {
		t.Fatal(source)
	}
	batch := []measurement.Evidence{{Action: "other", Event: "e"}, {Action: source.Action}}
	if pairs, err := Verified(t.Context(), nil, batch); err != nil || len(pairs) != 0 {
		t.Fatal(pairs, err)
	}
	batch = append(batch, measurement.Evidence{Action: source.Action, Event: "e", User: "me"}, measurement.Evidence{Action: source.Action, Event: "f", User: "you"})
	if _, err := Verified(t.Context(), testdb.Offline(t, testdb.Failure()).DB, batch); err == nil {
		t.Fatal("query failed")
	}
	db := testdb.Offline(t, testdb.Rows("activityMembers", bson.M{"ownerId": "e", "userId": "me"}, bson.M{"ownerId": "f", "userId": "me"}))
	pairs, err := Verified(t.Context(), db.DB, batch)
	if err != nil || len(pairs) != 2 || !pairs[[2]string{"e", "me"}] || pairs[[2]string{"f", "you"}] || db.Commands[0].Lookup("filter", "status").StringValue() != "accepted" {
		t.Fatal(pairs, err)
	}
}
