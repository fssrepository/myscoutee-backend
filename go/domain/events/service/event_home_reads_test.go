package service

import (
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"strings"
	"unicode/utf8"
)

func TestEventReports(t *testing.T) {
	ctx := t.Context()
	active := bson.M{"status": "A", "acceptedMembers": 3, "creatorUserId": "c", "admins": bson.A{"a"}}
	inactive := bson.M{"status": "D", "acceptedMembers": 100}
	oid := bson.NewObjectID()
	if memberID(bson.M{"_id": oid}) != oid.Hex() {
		t.Fatal("object id")
	}
	db := testdb.Offline(t, testdb.Failure(), eventRows(inactive, bson.M{"status": "A"}, active, bson.M{"status": "A"}, inactive), testdb.Failure(), eventRows(bson.M{"status": "pending", "userId": "p"}, bson.M{"status": "accepted", "_id": oid, "userId": "a"}, bson.M{"status": "accepted", "_id": "ignored", "syncKey": "k", "userId": "c"}))
	if _, err := ReportEvent(ctx, db.DB, "e"); err == nil {
		t.Fatal("lookup")
	}
	best, err := ReportEvent(ctx, db.DB, "e")
	if err != nil || !ReportOrganizer(best, "c") || !ReportOrganizer(best, "a") || ReportOrganizer(best, "") || ReportOrganizer(inactive, "a") || ReportOrganizer(best, "b") {
		t.Fatal(best, err)
	}
	if _, err := ReportMembers(ctx, db.DB, "e", "a", "c"); err == nil {
		t.Fatal("members")
	}
	if m, err := ReportMembers(ctx, db.DB, "e", "a", "c"); err != nil || len(m) != 2 || m["a"] != oid.Hex() || m["c"] != "k" {
		t.Fatal(m, err)
	}
}

func TestFeedEventAccess(t *testing.T) {
	ctx := t.Context()
	user := bson.M{"userId": "u"}
	friend := bson.M{"sourceId": "f", "creatorUserId": "c", "visibility": "Friends only", "startAtIso": "2027-01-01"}
	events := eventRows(bson.M{}, bson.M{"sourceId": "room", "eventType": "tournament-room"},
		bson.M{"sourceId": "a", "visibility": "Invitation only", "admins": bson.A{"u"}},
		bson.M{"sourceId": "hidden", "visibility": "Invitation only"},
		bson.M{"sourceId": "invited", "visibility": "Invitation only"},
		friend, bson.M{"sourceId": "stranger", "visibility": "Friends only"},
		bson.M{"sourceId": "b"}, bson.M{"sourceId": "b", "activity": 4, "title": "selected"}, bson.M{"sourceId": "b", "activity": 1})
	members := eventRows(bson.M{"ownerId": "invited", "status": "pending"})
	friends := eventRows(bson.M{"leftUserId": "u", "rightUserId": "c"})
	fail := testdb.Failure()
	for _, steps := range [][]bson.D{{fail}, {events, fail}, {events, members, fail}} {
		db := testdb.Offline(t, steps...)
		if _, err := FeedEventOptions(ctx, db.DB, user, []string{"f"}); err == nil || len(db.Commands) != len(steps) {
			t.Fatal(err, db.Commands)
		}
	}
	db := testdb.Offline(t, events, members, friends, eventRows(friend), eventRows(), friends)
	list, err := FeedEventOptions(ctx, db.DB, user, nil)
	if err != nil || len(list) != 4 || list[0].Event.ID != "f" || list[1].Event.ID != "a" || list[2].Event.Title != "selected" || list[3].Event.ID != "invited" {
		t.Fatal(list, err)
	}
	if list, err = FeedEventOptions(ctx, db.DB, user, []string{"f"}); err != nil || len(list) != 1 || db.Commands[3].Lookup("filter", "sourceId", "$in", "0").StringValue() != "f" {
		t.Fatal(list, err)
	}
}

func TestCalendarExport(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	db := testdb.Offline(t, testdb.Failure(), eventRows(), eventRows())
	if _, err := ExportCalendar(t.Context(), db.DB, nil, now); err == nil {
		t.Fatal("lookup")
	}
	if data, err := ExportCalendar(t.Context(), db.DB, nil, now); err != nil || data != "" {
		t.Fatal(data, err)
	}
	if s := calendarEscape("a\r\nb\t\\;,\x01\x7f"); s != "a\\nb\t\\\\\\;\\," {
		t.Fatal(s)
	}
	start, mid, end := "2026-01-01T10:00:00Z", "2026-01-01T11:00:00Z", "2026-01-01T12:00:00Z"
	first := dto.Event{ID: new("a"), Status: "A", CreatorUserID: new("u"), Title: "első", StartAtISO: &start, EndAtISO: &mid}
	last := dto.Event{ID: new("b"), Status: "A", CurrentUserMembershipStatus: "accepted", Title: strings.Repeat("árvíz", 40), Location: "a,b", StartAtISO: &mid, EndAtISO: &end}
	var rows []dto.Event
	for _, change := range []func(*dto.Event){
		func(e *dto.Event) { e.Status = "D" }, func(e *dto.Event) { e.Cancelled = true }, func(e *dto.Event) { e.ModerationStatus = new("blocked") },
		func(e *dto.Event) { e.CreatorUserID = nil }, func(e *dto.Event) { e.ID = nil }, func(e *dto.Event) { e.StartAtISO = nil }, func(e *dto.Event) { e.EndAtISO = nil }, func(e *dto.Event) { e.EndAtISO = &start },
		func(e *dto.Event) {
			e.StartAtISO = new("2025-01-01T00:00:00Z")
			e.EndAtISO = new("2026-01-01T00:00:00Z")
		},
	} {
		e := first
		change(&e)
		rows = append(rows, e)
	}
	if got := renderCalendar("u", rows, now); got != "" {
		t.Fatal(got)
	}
	got := renderCalendar("u", append(rows, last, first, first), now)
	for _, line := range strings.Split(got, "\r\n") {
		if len(line) > 75 || !utf8.ValidString(line) {
			t.Fatal(line)
		}
	}
	plain := strings.ReplaceAll(got, "\r\n ", "")
	if strings.Count(got, "BEGIN:VEVENT") != 2 || !strings.Contains(plain, "LOCATION:a\\,b") || !strings.Contains(plain, last.Title) || strings.Index(plain, first.Title) < 0 || strings.Index(plain, first.Title) > strings.Index(plain, last.Title) {
		t.Fatal(got)
	}
}
