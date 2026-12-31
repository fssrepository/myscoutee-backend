package service

import (
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func feedbackAccess(steps ...bson.D) []bson.D {
	return append([]bson.D{testdb.Rows("activityMembers", bson.M{"status": "accepted"}), testdb.Rows("events", endedEvent()), testdb.Rows("accessPolicyDefinitions", bson.M{"resourceType": "event", "permission": "participate", "required": bson.A{"acceptedParticipation"}}), testdb.Rows("accessGrants")}, steps...)
}

func TestStateAnswersAndRemovalOrder(t *testing.T) {
	answers := testdb.Rows("feedbackAnswers", bson.M{}, bson.M{"eventId": "a"}, bson.M{"eventId": "a", "cardId": "1", "targetUserId": "u"}, bson.M{"eventId": "a", "cardId": "2", "tags": bson.A{"tag"}})
	state := testdb.Rows(states, bson.M{"eventId": "a", "submittedAtIso": "1"}, bson.M{"eventId": "b", "removed": true, "removedAtIso": "2"})
	for _, steps := range [][]bson.D{{testdb.Failure()}, {answers, testdb.Failure()}} {
		if _, err := QueryStates(t.Context(), testdb.Offline(t, steps...).DB, "me", nil); err == nil {
			t.Fatal("failed query")
		}
	}
	db := testdb.Offline(t, answers, state)
	rows, err := QueryStates(t.Context(), db.DB, "me", nil)
	if err != nil || len(rows) != 2 || rows[0]["eventId"] != "b" || len(rows[0]["answersByCardId"].(bson.M)) != 0 {
		t.Fatal(rows, err)
	}
	cards := rows[1]["answersByCardId"].(bson.M)
	if len(cards) != 2 || cards["1"].(bson.M)["targetUserId"] != "u" || cards["2"].(bson.M)["targetUserId"] != nil {
		t.Fatal(cards)
	}
}

func TestFeedbackEventSelection(t *testing.T) {
	now := time.Date(2024, 1, 1, 12, 0, 0, 0, time.UTC)
	event := endedEvent()
	duplicate := endedEvent()
	duplicate["ownerUserId"] = "other"
	smaller := endedEvent()
	smaller["acceptedMemberUserIds"] = bson.A{}
	if preferEvent(duplicate, event) || preferEvent(smaller, event) || !preferEvent(event, smaller) {
		t.Fatal("event preference")
	}
	db := testdb.Offline(t, testdb.Rows("events", duplicate, event, duplicate))
	if row, err := feedbackEvent(t.Context(), db.DB, "me", "e", now); err != nil || row["ownerUserId"] != "host" {
		t.Fatal(row, err)
	}
	for _, user := range []string{"host", "other", "me"} {
		if user == "me" {
			event["status"] = "T"
		}
		if row, err := feedbackEvent(t.Context(), testdb.Offline(t, testdb.Rows("events", event)).DB, user, "e", now); err != nil || row != nil {
			t.Fatal(row, err)
		}
	}
}

func TestCounterTransition(t *testing.T) {
	for _, tc := range []struct {
		state              bson.M
		submitted, removed bool
		amount             int
	}{
		{nil, true, false, 1}, {bson.M{"submittedAtIso": "now"}, true, true, -1},
	} {
		fields := bson.M{}
		prepareTransition(fields, tc.state, bson.M{"admins": bson.A{"me", "other"}}, "me", tc.submitted, tc.removed)
		deltas := fields["counterChange"].(bson.M)["deltas"].(bson.M)
		if deltas["me"].(bson.M)["ownEvents"] != tc.amount || deltas["other"].(bson.M)["ownEvents"] != tc.amount {
			t.Fatal(fields)
		}
	}
}

func TestChangeFeedbackState(t *testing.T) {
	user := bson.M{"userId": "me"}
	if code := ChangeState(t.Context(), nil, nil, "note", "e", ""); code != 403 {
		t.Fatal(code)
	}
	w, fail, empty, event := testdb.Written(1), testdb.Failure(), testdb.Rows(states), testdb.Rows("events", endedEvent())
	for _, tc := range []struct {
		name, action string
		steps        []bson.D
		want         int
	}{
		{"policy", "remove", []bson.D{fail}, 503},
		{"event failure", "remove", feedbackAccess(fail), 503},
		{"no event", "remove", feedbackAccess(testdb.Rows("events")), 404},
		{"state lookup", "note", feedbackAccess(fail), 503},
		{"pending update", "note", feedbackAccess(testdb.Rows(states, bson.M{"counterChange": true})), 503},
		{"write", "note", feedbackAccess(empty, fail), 503},
		{"save note", "note", feedbackAccess(empty, w), 200},
		{"remove", "remove", feedbackAccess(event, empty, w, w, w), 200},
		{"restore", "restore", feedbackAccess(event, testdb.Rows(states, bson.M{"_id": "s", "removed": true}), w, w, w), 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			status := ChangeState(t.Context(), db.DB, user, tc.action, "e", "note")
			if status != tc.want || len(db.Commands) != len(tc.steps) {
				t.Fatal(status, len(db.Commands))
			}
			if tc.want == 200 {
				switch tc.action {
				case "note":
					if db.Commands[5].Lookup("documents", "0", "organizerNote").StringValue() != "note" {
						t.Fatal(db.Commands)
					}
				case "remove":
					if !db.Commands[6].Lookup("documents", "0", "removed").Boolean() {
						t.Fatal(db.Commands)
					}
				case "restore":
					if db.Commands[6].Lookup("updates", "0", "u", "$set", "removed").Boolean() {
						t.Fatal(db.Commands)
					}
				}
			}
		})
	}
}
