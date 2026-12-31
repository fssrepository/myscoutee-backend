package service

import (
	"slices"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func hiddenIDs(ids ...string) bson.D {
	return bson.D{{Key: "ok", Value: 1}, {Key: "values", Value: append([]string{}, ids...)}}
}

func TestFeedbackEvents(t *testing.T) {
	event := endedEvent()
	event["campaignId"] = "c"
	other := endedEvent()
	other["sourceId"], other["campaignId"], other["startAtIso"] = "other", "c", "2023-12-31T10:00:00Z"
	trash := endedEvent()
	trash["sourceId"], trash["status"] = "trash", "T"
	wrong := endedEvent()
	wrong["sourceId"] = "wrong"
	attendee := endedEvent()
	attendee["sourceId"], attendee["admins"] = "mine", bson.A{"me"}
	copyEvent := bson.M{"sourceId": "e", "creatorUserId": "host"}
	db := testdb.Offline(t, testdb.Rows("events", bson.M{}, trash, wrong, attendee, bson.M{"sourceId": "bad"}, copyEvent, event, copyEvent, other))
	got, err := feedbackEvents(t.Context(), db.DB, "me", false, "c", "")
	if err != nil || len(got) != 2 || got[0]["sourceId"] != "other" || got[1]["sourceId"] != "e" || db.Commands[0].Lookup("filter", "acceptedMemberUserIds").StringValue() != "me" {
		t.Fatal(got, err)
	}
}

func receivedReplies() []bson.D {
	other := endedEvent()
	other["sourceId"] = "other"
	owned := testdb.Rows("events", endedEvent(), other)
	state := testdb.Rows(states, bson.M{}, bson.M{"viewerUserId": "host"}, bson.M{"viewerUserId": "x"}, bson.M{"eventId": "e", "viewerUserId": "silent"}, bson.M{"eventId": "e", "viewerUserId": "a", "updatedDate": "2024-01-03T10:00:00Z"}, bson.M{"eventId": "e", "viewerUserId": "b", "organizerNote": "note", "updatedDate": "2024-01-04T10:00:00Z"})
	answer := bson.M{"eventId": "e", "viewerUserId": "a", "kind": "event", "primaryValue": "good", "secondaryValue": "improve", "personalityTraitIds": bson.A{"z", "a", "a"}}
	answers := testdb.Rows("feedbackAnswers", answer, answer, bson.M{"eventId": "e", "viewerUserId": "b", "kind": "attendee"})
	users := testdb.Rows("users", bson.M{"userId": "a", "name": "Alice", "gender": "woman", "images": bson.A{" pic "}})
	return []bson.D{owned, state, answers, users}
}

func TestReceived(t *testing.T) {
	for i := range receivedReplies() {
		steps := receivedReplies()
		steps[i] = testdb.Failure()
		if _, err := Received(t.Context(), testdb.Offline(t, steps...).DB, "host", nil); err == nil {
			t.Fatal(i)
		}
	}
	if got, err := Received(t.Context(), testdb.Offline(t, testdb.Rows("events")).DB, "host", nil); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
	db := testdb.Offline(t, receivedReplies()...)
	got, err := Received(t.Context(), db.DB, "host", nil)
	if err != nil || len(got) != 1 || got[0]["eventId"] != "e" || db.Commands[0].Lookup("filter", "admins").StringValue() != "host" {
		t.Fatal(got, err)
	}
	list := got[0]["entries"].([]bson.M)
	if len(list) != 2 || list[0]["viewerName"] != "b" || list[1]["viewerName"] != "Alice" || list[1]["viewerImageUrl"] != "pic" || list[1]["viewerGender"] != "woman" {
		t.Fatal(list)
	}
}

func TestStat(t *testing.T) {
	host := bson.M{"userId": "host"}
	for _, tc := range []struct {
		id      string
		profile bson.M
	}{{"", host}, {"e", nil}, {"e", host}} {
		row, err := Stat(t.Context(), testdb.Offline(t, testdb.Rows("events")).DB, tc.profile, tc.id)
		if err != nil || row["totalResponses"] != 0 {
			t.Fatal(row, err)
		}
	}
	replies := receivedReplies()
	steps := []bson.D{replies[0], hiddenIDs("blocked"), replies[1], replies[2]}
	for i := range steps {
		failed := slices.Clone(steps)
		failed[i] = testdb.Failure()
		if _, err := Stat(t.Context(), testdb.Offline(t, failed...).DB, host, "e"); err == nil {
			t.Fatal(i)
		}
	}
	db := testdb.Offline(t, steps...)
	row, err := Stat(t.Context(), db.DB, host, "e")
	if err != nil || row["totalResponses"] != 2 || db.Commands[0].Lookup("filter", "sourceId").StringValue() != "e" {
		t.Fatal(row, err)
	}
	sections := row["sections"].([]bson.M)
	for i, key := range []string{"good", "improve", "a"} {
		first := sections[i]["options"].([]bson.M)[0]
		if first["key"] != key || first["count"] != 1 {
			t.Fatal(sections)
		}
	}
}

func TestNoReceivedEntries(t *testing.T) {
	db := testdb.Offline(t, testdb.Rows("events", endedEvent()), testdb.Rows(states), testdb.Rows("feedbackAnswers"))
	if got, err := Received(t.Context(), db.DB, "host", nil); err != nil || len(got) != 0 || len(db.Commands) != 3 {
		t.Fatal(got, err)
	}
}
