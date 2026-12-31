package service

import (
	"context"
	"errors"
	"testing"
	"time"

	accounts "github.com/fssrepository/myscoutee-backend/go/domain/accounts/api"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	changes "github.com/fssrepository/myscoutee-base/server/go/common/config/mongo"
	"github.com/fssrepository/myscoutee-base/server/go/common/util"
	localization "github.com/fssrepository/myscoutee-base/server/go/domain/localization/service"
	jobs "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/service"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func TestMessageIndexes(t *testing.T) {
	w := testdb.Written(1)
	for i := 0; i <= 4; i++ {
		steps := []bson.D{w, w, w, w}
		if i < 4 {
			steps[i] = testdb.Failure()
		}
		db := testdb.Offline(t, steps...)
		err := EnsureMessageIndexes(t.Context(), db.DB)
		if (err == nil) != (i == 4) || len(db.Commands) != min(i+1, 4) {
			t.Fatal(err, len(db.Commands))
		}
		if !db.Commands[0].Lookup("indexes", "0", "unique").Boolean() {
			t.Fatal(db.Commands)
		}
	}
}

func TestPollMessages(t *testing.T) {
	t.Setenv("ADMIN_STATS_ENABLED", "false")
	worker := MessageWorker{Labels: localization.Consumer(nil)}
	worker.Watch(&changes.Changes{}, nil, jobs.Outbox{})
	cfg := timedRule("scheduled-messages")
	rule, saved, fail := ruleRows(cfg), previousTask(cfg), testdb.Failure()
	idle := ruleRows(bson.M{"ruleKey": "scheduled-messages"})
	start := time.Now().UTC().Truncate(time.Millisecond)
	task := func(delta time.Duration) bson.M {
		return bson.M{"taskKey": "key", "dueAtIso": util.ISO(start.Add(delta))}
	}
	due := testdb.Rows(messageTasks, bson.M{}, task(-time.Hour), task(time.Hour))
	full := make([]bson.M, 50)
	for i := range full {
		full[i] = bson.M{}
	}
	for _, tc := range []struct {
		name, ms string
		steps    []bson.D
		failed   bool
		delay    time.Duration
	}{
		{"registry", "", []bson.D{fail}, true, 0},
		{"config", "0", []bson.D{rule, fail}, true, 0},
		{"gone", "9223372036854775807", []bson.D{rule, ruleRows()}, false, 0},
		{"unset", "", []bson.D{rule, idle}, false, 0},
		{"disabled", "", []bson.D{rule, ruleRows(bson.M{"enabled": false})}, false, 0},
		{"begin", "", []bson.D{rule, rule, fail}, true, 0},
		{"query", "", []bson.D{rule, rule, rule, saved, fail, saved}, true, 0},
		{"no run", "", []bson.D{idle, rule, fail}, true, 0},
		{"finish", "", []bson.D{rule, rule, rule, saved, due, fail}, true, 0},
		{"execute", "", []bson.D{idle, rule, due, fail}, true, 0},
		{"completed", "5000", []bson.D{rule, rule, rule, saved, due, saved, ruleRows()}, false, time.Hour - 5*time.Second},
		{"full", "", []bson.D{idle, rule, testdb.Rows(messageTasks, full...)}, false, 5 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("SCHEDULED_MESSAGES_WORKER_LOOKAHEAD_MS", tc.ms)
			db := testdb.Offline(t, tc.steps...)
			next, err := worker.messageSubscription(&jobs.NotificationRuleRegistry{DB: db.DB}, jobs.Outbox{DB: db.DB}).Run(t.Context())
			if (err != nil) != tc.failed || len(db.Commands) != len(tc.steps) {
				t.Fatal(next, err, len(db.Commands))
			}
			if tc.delay == 0 && !next.IsZero() || tc.delay > 0 && (next.Before(start.Add(tc.delay)) || next.After(time.Now().Add(tc.delay))) {
				t.Fatal(next, tc.delay)
			}
			if tc.name == "completed" && db.Commands[5].Lookup("update", "$set", "runState.lastRunCount").AsInt64() != 1 {
				t.Fatal(db.Commands[5])
			}
		})
	}
	t.Setenv("SCHEDULED_MESSAGES_WORKER_LOOKAHEAD_MS", "60000")
	full[1] = task(40 * time.Second)
	groups := ruleRows(bson.M{"ruleKey": "scheduled-messages"}, bson.M{"ruleKey": "scheduled-messages", "baseGroupId": "a"}, bson.M{"ruleKey": "scheduled-messages", "baseGroupId": "b"})
	db := testdb.Offline(t, groups, rule, testdb.Rows(messageTasks, full...), rule, testdb.Rows(messageTasks, task(20*time.Second)), rule, testdb.Rows(messageTasks, task(30*time.Second)))
	next, err := worker.Run(t.Context(), &jobs.NotificationRuleRegistry{DB: db.DB}, jobs.Outbox{})
	if err != nil || !next.Equal(start.Add(20*time.Second)) {
		t.Fatal(next, err)
	}
}

const inactiveAction = "user.profile.inactivate-after-inactivity"

func TestRunMessage(t *testing.T) {
	rule := ruleRows(timedRule("scheduled-messages"))
	w, fail := testdb.Written(1), testdb.Failure()
	tracked := previousTask(bson.M{"pendingCounterTracked": true, "actionKey": prepareFeedback})
	unknown := previousTask(bson.M{"actionKey": "unknown"})
	next := time.Now().Add(time.Hour)
	worker := MessageWorker{Inactivate: func(context.Context, *mongo.Database, bool, string, int, time.Time) (accounts.InactivityOutcome, error) {
		return accounts.InactivityOutcome{Status: "scheduled", NextDue: &next}, nil
	}}
	if err := worker.runMessage(t.Context(), jobs.JobRule{}, jobs.Outbox{}, nil, nil); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		steps  []bson.D
		failed bool
	}{
		{"read", []bson.D{fail}, true},
		{"gone", []bson.D{ruleRows()}, false},
		{"unset", []bson.D{ruleRows(bson.M{})}, false},
		{"disabled", []bson.D{ruleRows(bson.M{"enabled": false})}, false},
		{"lost claim", []bson.D{rule, previousTask(nil)}, false},
		{"claim", []bson.D{rule, fail}, true},
		{"audit", []bson.D{rule, tracked, fail}, true},
		{"save", []bson.D{rule, tracked, w, fail}, true},
		{"counter", []bson.D{rule, tracked, w, w, fail}, true},
		{"superseded", []bson.D{rule, tracked, w, testdb.Written(0), w}, false},
		{"unknown", []bson.D{rule, unknown, w, w, w}, false},
		{"invalid snapshot", []bson.D{rule, tracked, w, w, w, w}, false},
		{"retry", []bson.D{rule, previousTask(bson.M{"pendingCounterTracked": true, "actionKey": inactiveAction}), w, w, w}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			job := jobs.JobRule{Registry: &jobs.NotificationRuleRegistry{DB: db.DB}, Key: "scheduled-messages"}
			due := bson.M{"taskKey": "key", "_id": "t"}
			if tc.name == "lost claim" {
				due["_id"] = bson.NewObjectID()
			}
			err := worker.runMessage(t.Context(), job, jobs.Outbox{DB: db.DB}, due, nil)
			if (err != nil) != tc.failed || len(db.Commands) != len(tc.steps) {
				t.Fatal(err, len(db.Commands))
			}
			if tc.name == "retry" && db.Commands[3].Lookup("updates", "0", "u", "$set", "dueAtIso").StringValue() != util.ISO(next) {
				t.Fatal(db.Commands[3])
			}
			if tc.name == "invalid snapshot" && db.Commands[3].Lookup("updates", "0", "u", "$set", "status").StringValue() != "failed" {
				t.Fatal(db.Commands[3])
			}
		})
	}
}

func TestInactivityOutcomes(t *testing.T) {
	for _, tc := range []struct {
		days   string
		want   int
		status string
	}{{"bad", 30, "completed"}, {"0", 1, "rescheduled"}, {"7", 7, "error"}} {
		worker := MessageWorker{Inactivate: func(_ context.Context, _ *mongo.Database, demo bool, id string, days int, now time.Time) (accounts.InactivityOutcome, error) {
			if days != tc.want || !demo || id != "u" {
				t.Fatal(days, demo, id)
			}
			result := accounts.InactivityOutcome{Status: "completed", Profile: bson.M{"userId": id}}
			switch tc.status {
			case "error":
				return result, errors.New("failed")
			case "rescheduled":
				result.Status = "scheduled"
				result.NextDue = &now
			}
			return result, nil
		}}
		db := testdb.Offline(t, testdb.Written(1))
		result, err := worker.execute(t.Context(), bson.M{"actionKey": inactiveAction, "userId": "u", "payload": bson.M{"inactive_days": tc.days}}, jobs.Outbox{DB: db.DB, Demo: true}, nil, "run")
		if tc.status == "error" {
			if err == nil {
				t.Fatal(result)
			}
			continue
		}
		if err != nil || db.Commands[0].Lookup("documents", "0", "status").StringValue() != tc.status || (result.count == 1) != (tc.status == "completed") {
			t.Fatal(result, err)
		}
	}
}
