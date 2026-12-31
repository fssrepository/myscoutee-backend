package service

import (
	"slices"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestCompletedTables(t *testing.T) {
	event := endedEvent()
	event["mode"] = "Mingle"
	event["startAtIso"] = "2024-01-01T10:00:00Z"
	event["ownerUserId"] = "owner"
	me := bson.M{"userId": "me"}
	if _, err := cardsByEvent(t.Context(), testdb.Offline(t, testdb.Failure()).DB, me, []bson.M{event}); err == nil {
		t.Fatal("failed rounds")
	}
	rounds := testdb.Rows("activityMingleRounds",
		bson.M{"eventId": "e", "tables": bson.A{bson.M{"memberUserIds": bson.A{"other"}}, bson.M{"memberUserIds": bson.A{"b", "me", "owner", "absent"}}}},
		bson.M{"eventId": "e", "tables": bson.A{bson.M{"memberUserIds": bson.A{"me", "a", "b"}}}})
	users := testdb.Rows("users", bson.M{"userId": "owner", "images": bson.A{"pic"}, "age": 35}, bson.M{"userId": "a"}, bson.M{"userId": "b"}, bson.M{"userId": "other"})
	db := testdb.Offline(t, rounds, users)
	got, err := cardsByEvent(t.Context(), db.DB, me, []bson.M{event})
	cards := got["e"]
	if err != nil || len(cards) != 3 || cards[1]["targetUserId"] != "b" || cards[2]["targetUserId"] != "a" || db.Commands[0].Lookup("filter", "status").StringValue() != "COMPLETED" {
		t.Fatal(cards, err)
	}
	if host := cards[0]; host["targetImageUrl"] != "pic" || host["targetAge"] != 35 || host["eventLabel"] != "Mon, Jan 1 10:00" || host["attendeeUserId"] != nil {
		t.Fatal(host)
	}
	mergeAnswers(cards, []bson.M{{"kind": "event", "primaryValue": "first"}, {"kind": "event", "primaryValue": "ignored"}, {"kind": "attendee", "targetUserId": "b", "secondaryValue": "b"}})
	if cards[0]["answerPrimary"] != "first" || cards[1]["answerSecondary"] != "b" || cards[2]["answerPrimary"] != "" {
		t.Fatal(cards)
	}
}

func detailSteps() []bson.D {
	return []bson.D{testdb.Rows("events", endedEvent()), testdb.Rows("users", bson.M{"userId": "host"}), testdb.Rows(states, bson.M{"organizerNote": "thanks"}), testdb.Rows("feedbackAnswers", bson.M{"cardId": "feedback-event-e", "primaryValue": "good"})}
}

func TestFeedbackDetail(t *testing.T) {
	me := bson.M{"userId": "me"}
	for _, tc := range []struct {
		profile bson.M
		id      string
	}{{me, ""}, {nil, "e"}, {me, "e"}} {
		db := testdb.Offline(t, testdb.Rows("events"))
		got, err := Detail(t.Context(), db.DB, tc.profile, tc.id)
		if err != nil || len(got["cards"].([]bson.M)) != 0 {
			t.Fatal(got, err)
		}
	}
	for i := range detailSteps() {
		steps := detailSteps()
		steps[i] = testdb.Failure()
		db := testdb.Offline(t, steps...)
		if _, err := Detail(t.Context(), db.DB, me, "e"); err == nil || len(db.Commands) != i+1 {
			t.Fatal(err, len(db.Commands))
		}
	}
	for _, fallback := range []bool{false, true} {
		steps := detailSteps()
		wantHost, wantNote := "host", "thanks"
		if fallback {
			steps[1], steps[2] = testdb.Rows("users"), testdb.Rows(states)
			wantHost, wantNote = "me", ""
		}
		got, err := Detail(t.Context(), testdb.Offline(t, steps...).DB, me, "e")
		if err != nil || got["organizerNote"] != wantNote {
			t.Fatal(got, err)
		}
		cards := got["cards"].([]bson.M)
		if len(cards) != 1 || cards[0]["targetUserId"] != wantHost || cards[0]["answerPrimary"] != "good" || !slices.Equal(cards[0]["selectedTraitIds"].([]string), []string{}) {
			t.Fatal(cards)
		}
	}
}
