package service

import (
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	jobs "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/service"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestMingleDeadlines(t *testing.T) {
	t.Setenv("ADMIN_STATS_ENABLED", "false")
	rule, saved := eventRule("event-mingle-advance")
	none, fail := eventRows(), testdb.Failure()
	past := eventRows(bson.M{"phaseEndsAtIso": "2000-01-01T10:00:00Z"})
	future := eventRows(bson.M{"phaseEndsAtIso": "2099-01-01T10:00:00Z"})
	for _, tc := range []struct {
		name            string
		steps           []bson.D
		fail, scheduled bool
	}{
		{"probe", []bson.D{fail}, true, false}, {"idle", []bson.D{none}, false, false}, {"invalid", []bson.D{eventRows(bson.M{})}, false, false},
		{"future", []bson.D{future}, false, true}, {"configuration", []bson.D{past, fail}, true, false},
		{"done", []bson.D{past, rule, rule, saved, none, saved, none}, false, false},
		{"retry", []bson.D{past, rule, rule, saved, none, saved, past}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			stream := new(eventStream)
			(EventScheduler{}).WatchMingle(stream, &jobs.NotificationRuleRegistry{DB: db.DB}, jobs.Outbox{DB: db.DB, Routing: eventRouting(false)})
			earliest := time.Now().Add(5 * time.Second)
			next, err := stream.Run(t.Context())
			if stream.Name != "mingle-phase" || (err != nil) != tc.fail || next.IsZero() == tc.scheduled || len(db.Commands) != len(tc.steps) || tc.scheduled && next.Before(earliest) {
				t.Fatal(next, err, db.Commands)
			}
		})
	}
}
func TestAdvanceMingleGroup(t *testing.T) {
	none, fail := eventRows(), testdb.Failure()
	session := bson.M{"eventId": "e", "revision": 1}
	for _, tc := range []struct {
		name  string
		steps []bson.D
	}{
		{"scope", nil}, {"aggregate", []bson.D{fail}}, {"decode", []bson.D{eventRows(session)}},
		{"continue", []bson.D{eventRows(session, session, session), fail, none, none, none, eventRows(session)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			out := jobs.Outbox{DB: db.DB, Routing: eventRouting(tc.name == "scope")}
			if tc.name == "decode" {
				out.DB = invalidEventDB(db, 0)
			}
			err := (EventScheduler{}).advanceMingleGroup(t.Context(), out, nil)
			if (err == nil) != (tc.name == "continue") || len(db.Commands) != len(tc.steps) {
				t.Fatal(err, db.Commands)
			}
		})
	}
}
func TestMinglePublication(t *testing.T) {
	ctx := t.Context()
	none, fail, ok := eventRows(), testdb.Failure(), testdb.Written(1)
	pending := eventRows(bson.M{"_id": "s", "eventId": "e", "revision": 3})
	db := testdb.Offline(t, none, pending, fail)
	for i := range 3 {
		if found, err := HasPendingPublication(ctx, db.DB); found != (i == 1) || (err != nil) != (i == 2) {
			t.Fatal(i, found, err)
		}
	}
	for i, steps := range [][]bson.D{nil, {fail}, {eventRows(bson.M{"revision": "invalid"})}} {
		if _, err := PendingPublication(ctx, testdb.Offline(t, steps...).DB, nil, eventRouting(i == 0)); err == nil {
			t.Fatal(i)
		}
	}
	db = testdb.Offline(t, pending, fail, eventRows(bson.M{"sourceId": "e", "ownerUserId": "v"}, bson.M{"sourceId": "e", "ownerUserId": "u", "creatorUserId": "u"}, bson.M{"sourceId": "e", "ownerUserId": "a", "admins": bson.A{"a"}}), ok)
	rows, err := PendingPublication(ctx, db.DB, nil, eventRouting(false))
	if err != nil || len(rows) != 1 || rows[0].Revision != 3 {
		t.Fatal(rows, err)
	}
	if PublicationOwners(ctx, db.DB, rows) == nil || PublicationOwners(ctx, db.DB, rows) != nil || rows[0].Owner != "u" {
		t.Fatal(rows)
	}
	if err = rows[0].Acknowledge(ctx, db.DB); err != nil || db.Commands[3].Lookup("updates", "0", "q", "revision").AsInt64() != 3 || !db.Commands[3].Lookup("updates", "0", "u", "$set", "encountersPublished").Boolean() {
		t.Fatal(err, db.Commands)
	}
}
