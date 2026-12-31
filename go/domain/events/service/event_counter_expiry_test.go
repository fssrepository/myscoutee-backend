package service

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	jobs "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/service"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func expiryScheduler(failure string) EventScheduler {
	fault := func(step string) error {
		if failure == step {
			return errors.New(step)
		}
		return nil
	}
	return EventScheduler{
		Following: func(context.Context, *mongo.Database, []string) error { return fault("following") },
		Feedback: func(_ context.Context, _ *mongo.Database, ids []string, _ time.Time) (int, error) {
			return len(ids), fault("feedback")
		},
	}
}

func TestExpiryJob(t *testing.T) {
	t.Setenv("ADMIN_STATS_ENABLED", "false")
	t.Setenv("EVENTS_COUNTER_EXPIRY_BATCH_SIZE", "invalid")
	rule, saved := eventRule(expiryRule)
	none, fail, ok := eventRows(), testdb.Failure(), testdb.Written(1)
	source := eventRows(bson.M{"_id": "t", "sourceId": "e"})
	run := func(steps ...bson.D) []bson.D { return append([]bson.D{rule, rule, saved, saved}, steps...) }
	for _, tc := range []struct {
		name  string
		steps []bson.D
		fail  bool
	}{
		{"rules", []bson.D{fail}, true}, {"begin", []bson.D{rule, fail}, true}, {"busy", []bson.D{rule, none}, false},
		{"claim", []bson.D{rule, rule, saved, fail, ok, saved}, true}, {"scope", run(ok, saved), true},
		{"scan", run(fail, ok, saved), true}, {"finish", run(none, none, none, none, none, none, fail), true},
		{"idle", run(none, none, none, none, none, none, saved), false},
		{"ticket", run(none, none, none, none, source, none, ok, saved), false},
		{"event", run(none, none, none, source, none, none, none, none, ok, saved), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			err := expiryScheduler("").RunExpiry(t.Context(), &jobs.NotificationRuleRegistry{DB: db.DB}, jobs.Outbox{DB: db.DB, Routing: eventRouting(tc.name == "scope")})
			if (err != nil) != tc.fail || len(db.Commands) != len(tc.steps) {
				t.Fatal(err, len(db.Commands))
			}
		})
	}
}

func TestEventExpiry(t *testing.T) {
	t.Setenv("EVENTS_COUNTER_EXPIRY_BATCH_SIZE", "5000")
	none, fail, ok := eventRows(), testdb.Failure(), testdb.Written(1)
	followers := eventRows(bson.M{"userId": "u"})
	source := eventRows(bson.M{"sourceId": "e", "_id": "t"}, bson.M{"sourceId": "e", "_id": "b"})
	all := []bson.D{followers, none, none, source, source, source, ok, none, none, ok}
	for _, tc := range []struct {
		name   string
		steps  []bson.D
		failed bool
	}{
		{"following", []bson.D{followers}, true}, {"feedback", all[:6], true}, {"complete", all, false},
	} {
		db := testdb.Offline(t, tc.steps...)
		result, err := expiryScheduler(tc.name).ExpireCounters(t.Context(), db.DB, nil, time.Now())
		if (err != nil) != tc.failed || len(db.Commands) != len(tc.steps) {
			t.Fatal(tc.name, err, len(db.Commands))
		}
		if !tc.failed && (result.Due != 1 || result.FeedbackUsers != 1 || result.FeedbackSources != 1 || result.Tickets != 1 || result.Events != 1 || db.Commands[3].Lookup("limit").AsInt64() != 1000) {
			t.Fatal(result)
		}
	}
	for i := range all {
		db := testdb.Offline(t, append(slices.Clone(all[:i]), fail)...)
		if _, err := expiryScheduler("").ExpireCounters(t.Context(), db.DB, nil, time.Now()); err == nil || len(db.Commands) != i+1 {
			t.Fatal(i, err, len(db.Commands))
		}
	}
}

func TestRefreshExpiredCounts(t *testing.T) {
	direct := eventRows(bson.M{}, bson.M{"sourceId": "old", "expired": true}, bson.M{"sourceId": "deleted", "status": "D"}, bson.M{"sourceId": "past", "endAtIso": "2001"},
		bson.M{"sourceId": "h", "ownerUserId": "u", "admins": bson.A{"u"}}, bson.M{"sourceId": "h", "ownerUserId": "u", "creatorUserId": "u", "startAtIso": "2099"}, bson.M{"sourceId": "d", "ownerUserId": "u"})
	var members, linked []bson.M
	for _, m := range []bson.M{{"ownerId": "i", "status": "I"}, {"ownerId": "a", "status": "pending", "requestKind": "invite"}, {"ownerId": "b", "status": "pending", "requestKind": "waitlist-invite"}, {"ownerId": "c", "status": "pending", "pendingSource": "admin"}, {"ownerId": "p", "status": "pending"}, {"ownerId": "d"}, {"ownerId": "x", "status": "deleted"}} {
		m["userId"] = "u"
		members = append(members, m)
		linked = append(linked, bson.M{"sourceId": m["ownerId"], "status": "D"}, bson.M{"sourceId": m["ownerId"], "acceptedMembers": 2}, bson.M{"sourceId": m["ownerId"]}, bson.M{"sourceId": m["ownerId"], "acceptedMembers": 3}, bson.M{"sourceId": m["ownerId"], "status": "T"})
	}
	members = append(members, bson.M{"userId": "u", "ownerId": "missing"})
	steps := []bson.D{eventRows(bson.M{"ownerUserId": "u"}), eventRows(bson.M{"userId": "u"}), direct, eventRows(members...), eventRows(linked...), testdb.Written(1)}
	for i := 2; i <= len(steps); i++ {
		fixture := steps
		if i < len(steps) {
			fixture = append(slices.Clone(steps[:i]), testdb.Failure())
		}
		db := testdb.Offline(t, fixture...)
		affected, updated, err := refreshExpired(t.Context(), db.DB, []string{"old"}, "2026")
		if (err != nil) != (i < len(steps)) || len(db.Commands) != len(fixture) {
			t.Fatal(i, err, len(db.Commands))
		}
		if err == nil {
			set := db.Commands[5].Lookup("updates", "0", "u", "0", "$set").Document()
			if affected != 1 || updated != 1 || set.Lookup("activities.event.active").AsInt64() != 2 || set.Lookup("activities.event.invitations").AsInt64() != 4 || set.Lookup("activities.event.hosting").AsInt64() != 1 {
				t.Fatal(affected, updated, set)
			}
		}
	}
}

func TestProjectCompletedMeetings(t *testing.T) {
	fail, ok, none := testdb.Failure(), testdb.Written(1), eventRows()
	round := eventRows(bson.M{"eventId": "missing"}, bson.M{"eventId": "e", "completedAtIso": "end", "tables": bson.A{"bad", bson.M{"memberUserIds": bson.A{"u"}}}})
	rows := eventRows(bson.M{"sourceId": "e", "title": "test", "endAtIso": "end"}, bson.M{"sourceId": "e"})
	members := eventRows(bson.M{"ownerId": "e", "userId": "u"})
	for _, tc := range []struct {
		name   string
		steps  []bson.D
		failed bool
	}{
		{"decode", []bson.D{round}, true}, {"round events", []bson.D{round, fail}, true}, {"round projection", []bson.D{round, rows}, true},
		{"round write", []bson.D{round, rows, fail}, true}, {"members", []bson.D{none, rows, fail}, true}, {"projection", []bson.D{none, rows, members}, true},
		{"event write", []bson.D{none, rows, members, fail}, true}, {"both", []bson.D{round, rows, ok, rows, members, ok}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			source := db.DB
			if tc.name == "decode" {
				source = invalidEventDB(db, 0)
			}
			s := EventScheduler{Meetings: func(_ context.Context, _ *mongo.Database, id, title, stamp string, groups [][]string) error {
				if id != "e" || title != "test" || stamp != "end" || len(groups) != 1 || !slices.Equal(groups[0], []string{"u"}) {
					t.Fatal(id, title, stamp, groups)
				}
				if tc.name == "projection" || tc.name == "round projection" {
					return errors.New("meeting")
				}
				return nil
			}}
			n, err := s.projectCompletedEvents(t.Context(), source, nil, "now", 10)
			if (err != nil) != tc.failed || len(db.Commands) != len(tc.steps) || !tc.failed && n != 2 {
				t.Fatal(n, err, len(db.Commands))
			}
			if err == nil && db.Commands[5].Lookup("updates", "0", "q", "endAtIso").StringValue() != "end" {
				t.Fatal(db.Commands)
			}
		})
	}
}
