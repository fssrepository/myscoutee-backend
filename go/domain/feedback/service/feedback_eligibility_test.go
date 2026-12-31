package service

import (
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func endedEvent() bson.M {
	return bson.M{"sourceId": "e", "creatorUserId": "host", "ownerUserId": "host", "endAtIso": "2024-01-01T10:00:00Z", "acceptedMemberUserIds": bson.A{"me"}}
}

func TestEligibilityDeltas(t *testing.T) {
	for _, tc := range []struct {
		state         bson.M
		desired, save bool
		bucket        string
		amount        int32
	}{
		{nil, false, false, "", 0},
		{nil, true, true, "pending", 1},
		{bson.M{"eligible": false}, true, true, "pending", 1},
		{bson.M{"eligible": true}, false, true, "", 0},
		{bson.M{"eligible": true}, true, true, "", 0},
		{bson.M{"eligible": true, "counterTracked": true}, true, false, "", 0},
		{bson.M{"eligible": true, "counterTracked": true}, false, true, "pending", -1},
		{bson.M{"removed": true}, false, true, "removed", -1},
		{bson.M{"submittedAtIso": "date"}, true, true, "", 0},
		{bson.M{"submittedAtIso": "date"}, false, true, "feedbacked", -1},
	} {
		got := eligibilityChange(eligibilityKey{"me", "e"}, tc.state, tc.desired, "now")
		if (got != nil) != tc.save || tc.save && got["counterTracked"] != tc.desired || (got["counterChangeId"] != nil) != (tc.amount != 0) {
			t.Fatal(tc, got)
		}
		if tc.amount != 0 && got["counterChange"].(bson.M)["deltas"].(bson.M)["me"].(bson.M)[tc.bucket] != tc.amount {
			t.Fatal(got)
		}
	}
}

func TestProjectFeedbackEligibility(t *testing.T) {
	now := time.Date(2024, 1, 1, 12, 0, 0, 0, time.UTC)
	if err := SyncFeedbackEligibility(t.Context(), nil, nil, now); err != nil {
		t.Fatal(err)
	}
	event := endedEvent()
	event["admins"] = bson.A{"admin"}
	event["acceptedMemberUserIds"] = bson.A{"me", "host", "admin", "known", "legacy"}
	copyEvent := bson.M{"sourceId": "e", "ownerUserId": "other", "creatorUserId": "host"}
	waiting := bson.M{"sourceId": "later", "endAtIso": "2024-01-01T10:01:00Z"}
	trash := bson.M{"sourceId": "trash", "endAtIso": event["endAtIso"], "status": "T"}
	events := testdb.Rows("events", copyEvent, event, copyEvent, waiting, trash)
	removed := bson.M{"_id": "old", "viewerUserId": "old", "eventId": "e", "eligible": true, "counterTracked": true}
	existing := testdb.Rows(states, removed, removed, bson.M{}, bson.M{"viewerUserId": "me"}, bson.M{"_id": "legacy", "eventId": "e", "viewerUserId": "legacy", "submittedAtIso": "date"}, bson.M{"eventId": "e", "viewerUserId": "known", "eligible": true, "counterTracked": true})
	w := testdb.Written(1)
	db := testdb.Offline(t, events, existing, w, w, w, w, w, w, w, testdb.Rows("events"), testdb.Rows("feedbackAnswers"), w, w, w)
	n, err := ProjectFeedbackEligibility(t.Context(), db.DB, []string{"e", "later", "missing", "trash", "e"}, now)
	if err != nil || n != 2 || len(db.Commands) != 14 {
		t.Fatal(err, n, len(db.Commands))
	}
	if db.Commands[2].Lookup("updates", "0", "u", "$set", "eligible").Boolean() || db.Commands[6].Lookup("documents", "0", "viewerUserId").StringValue() != "me" {
		t.Fatal(db.Commands)
	}
	for i, want := range []bool{true, false} {
		if db.Commands[12+i].Lookup("updates", "0", "u", "$set", "feedbackCountersProjected").Boolean() != want {
			t.Fatal(db.Commands[12+i])
		}
	}
}

func TestEligibilityWriteFailures(t *testing.T) {
	w, fail := testdb.Written(1), testdb.Failure()
	noEvents, empty := testdb.Rows("events"), testdb.Rows(states)
	if err := SyncFeedbackEligibility(t.Context(), testdb.Offline(t, noEvents, empty, w).DB, []string{"missing"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	event := testdb.Rows("events", endedEvent())
	old := testdb.Rows(states, bson.M{"eventId": "e", "viewerUserId": "me", "eligible": true})
	for _, steps := range [][]bson.D{
		{fail}, {event, fail}, {event, testdb.Rows(states, bson.M{"counterChange": true})},
		{noEvents, old, fail}, {noEvents, old, testdb.Written(0)}, {event, empty, fail},
		{event, empty, w, w, w, fail}, {noEvents, empty, fail},
	} {
		db := testdb.Offline(t, steps...)
		if err := SyncFeedbackEligibility(t.Context(), db.DB, []string{"e"}, time.Now()); err == nil || len(db.Commands) != len(steps) {
			t.Fatal(err, len(db.Commands), len(steps))
		}
	}
}

func TestRatingWeights(t *testing.T) {
	event := endedEvent()
	event["status"] = "A"
	for value, points := range map[string]int{"great": 3, "good": 2, "reliable": 2, "neutral": 1, "rough": 0} {
		got := impressionScores([]string{"me"}, []bson.M{{}, event}, []bson.M{{"viewerUserId": "me", "eventId": "missing", "primaryValue": "good"}, {"targetUserId": "me"}, {"viewerUserId": "other", "targetUserId": "me", "eventId": "e", "primaryValue": value}}, time.Now())
		if got["me"] != 2+points {
			t.Fatal(value, got)
		}
	}
}
