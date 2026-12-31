package service

import (
	"slices"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestFeedbackSnapshot(t *testing.T) {
	s := snapshot([]bson.M{{}, {"eventId": "e", "organizerNote": "note", "removed": true, "removedAtIso": "then", "submittedAtIso": "before", "answersByCardId": bson.M{"card": bson.M{"value": "ok"}, "bad": false}}, {"eventId": "f", "removed": true}, {"eventId": "g"}})
	if s.Notes["e"] != "note" || !s.Removed["f"] || s.RemovedAt["e"] != "then" || s.Submitted["e"] != "before" || !s.Cards["card"] || len(s.Answers) != 1 {
		t.Fatal(s)
	}
	const early = "2024-01-01T10:00:00Z"
	const late = "2024-01-02T10:00:00Z"
	got := latest([]bson.M{{}, {"updatedAtIso": "1970-01-01T00:00:00Z"}, {"submittedAtIso": early}, {"answers": []bson.M{{}, {"submittedAtIso": late}}}, {"updatedAtIso": early}})
	if got == nil || *got != *millis(late) {
		t.Fatal(got)
	}
}

func TestFeedbackOrdering(t *testing.T) {
	for _, tc := range []struct {
		filter string
		items  []pageItem
		want   string
	}{
		{"pending", []pageItem{{ID: "a"}, {ID: "b", Start: 2}, {ID: "c", Start: 1}, {ID: "d", Start: 1}}, "cdba"},
		{"feedbacked", []pageItem{{ID: "a", Start: 1, Title: "A"}, {ID: "b", Start: 1, Title: "B"}, {ID: "c", FeedbackAt: new(int64(2))}}, "cba"},
		{"removed", []pageItem{{ID: "a", Start: 1, FeedbackAt: new(int64(0))}, {ID: "b", Start: 3, RemovedAt: new(int64(0)), FeedbackAt: new(int64(2))}, {ID: "c", RemovedAt: new(int64(3))}}, "cba"},
		{"own-events", []pageItem{{ID: "a", Title: "B"}, {ID: "b", Title: "A"}, {ID: "c", Title: "A", Total: 1}, {ID: "d", Title: "A", FeedbackAt: new(int64(1))}, {ID: "e", Title: "A", FeedbackAt: new(int64(2))}, {ID: "f", Title: "A"}}, "cedbfa"},
	} {
		orderItems(tc.items, tc.filter)
		var got string
		for _, item := range tc.items {
			got += item.ID
		}
		if got != tc.want {
			t.Fatal(tc.filter, got)
		}
	}
}

func pageReplies() []bson.D {
	candidate := func(id string) bson.M { e := endedEvent(); e["sourceId"] = id; return e }
	done, removed, pending, hidden := candidate("done"), candidate("removed"), candidate("pending"), candidate("hidden")
	pending["acceptedMemberUserIds"] = bson.A{"me", "peer"}
	hidden["creatorUserId"] = "blocked"
	own := candidate("own")
	own["admins"] = bson.A{"me"}
	own["startAtIso"] = "2024-01-01T10:00:00Z"
	return []bson.D{
		testdb.Rows("events", pending, done, removed, hidden), testdb.Rows("events", own),
		testdb.Rows("users", bson.M{"userId": "peer"}, bson.M{"userId": "host"}, bson.M{"userId": "blocked", "blockedUserIds": bson.A{"me"}}),
		hiddenIDs("blocked"),
		testdb.Rows("feedbackAnswers", bson.M{"eventId": "pending", "cardId": "feedback-event-pending"}),
		testdb.Rows(states, bson.M{"eventId": "pending"}, bson.M{"eventId": "done", "submittedAtIso": "2024-01-03T10:00:00Z"}, bson.M{"eventId": "removed", "removed": true}),
		testdb.Rows(states, bson.M{"eventId": "own", "viewerUserId": "other", "organizerNote": "note"}),
		testdb.Rows("feedbackAnswers"), testdb.Rows("users"),
	}
}

func TestFeedbackPage(t *testing.T) {
	viewer := bson.M{"userId": "me"}
	for filter, want := range map[string]string{"": "pending", "own-events": "own", "feedbacked": "done", "removed": "removed"} {
		db := testdb.Offline(t, pageReplies()...)
		page, code := Page(t.Context(), db.DB, viewer, PageQuery{Filter: filter, PageSize: 10})
		if code != 200 || page["total"] != 1 || len(page["allItems"].([]pageItem)) != 3 {
			t.Fatal(code, page)
		}
		got := page["items"].([]pageItem)[0]
		if got.ID != want || want == "pending" && got.Pending != 1 || got.Own != (want == "own") {
			t.Fatal(filter, got)
		}
	}
	for i := range pageReplies() {
		steps := pageReplies()
		steps[i] = testdb.Failure()
		if _, code := Page(t.Context(), testdb.Offline(t, steps...).DB, viewer, PageQuery{}); code != 503 {
			t.Fatal(i, code)
		}
	}
	viewer["workspaceGroupId"] = "myscoutee-community"
	if _, code := Page(t.Context(), testdb.Offline(t, append(pageReplies(), testdb.Rows("communityGroups"))...).DB, viewer, PageQuery{}); code != 404 {
		t.Fatal(code)
	}
	if page, skip, left := (PageQuery{Page: -1, PageSize: 51}).window(slices.Repeat([]pageItem{{}}, 55)); len(page) != 50 || skip != 0 || left != 0 {
		t.Fatal(len(page), skip, left)
	}
}
