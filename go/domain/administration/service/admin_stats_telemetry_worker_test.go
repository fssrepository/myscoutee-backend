package service

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	changes "github.com/fssrepository/myscoutee-base/server/go/common/config/mongo"
	"github.com/fssrepository/myscoutee-base/server/go/common/redis"
	"github.com/fssrepository/myscoutee-base/server/go/domain/administration/config"
	localization "github.com/fssrepository/myscoutee-base/server/go/domain/localization/service"
	jobs "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/service"
	"go.mongodb.org/mongo-driver/v2/bson"
)

type fakeStream struct {
	read   func(map[string]string, int, time.Duration) (map[string][]redis.StreamRecord, error)
	remove func(string, []string) error
}

func (s fakeStream) ReadPayloads(_ context.Context, offsets map[string]string, n int, wait time.Duration) (map[string][]redis.StreamRecord, error) {
	return s.read(offsets, n, wait)
}
func (s fakeStream) DeleteRecords(_ context.Context, key string, ids []string) error {
	return s.remove(key, ids)
}

func TestWatchTelemetry(t *testing.T) {
	t.Setenv("ADMIN_STATS_ENABLED", "false")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	reg := &jobs.NotificationRuleRegistry{}
	WatchTelemetry(ctx, &changes.Changes{}, reg, nil)
	startTelemetry(ctx, nil, nil, nil, config.Stats{})
	for _, window := range []string{"bad", "0", "50"} {
		t.Setenv("ADMIN_STATS_TELEMETRY_WINDOW_MS", window)
		startTelemetry(ctx, &changes.Changes{}, reg, nil, config.DefaultStats())
	}
	var rev atomic.Uint64
	sub := telemetrySubscription("name", []string{"users"}, nil, &rev)
	sub.BeforeWakeup()
	sub.Disconnect()
	if due, err := sub.Run(ctx); err != nil || !due.IsZero() || rev.Load() != 2 {
		t.Fatal(err, due, rev.Load())
	}
}

func testWorker(db *testdb.Mock) *telemetryWorker {
	return &telemetryWorker{registry: &jobs.NotificationRuleRegistry{DB: db.DB}, cursors: map[string]*telemetryCursor{}, settings: config.Stats{Enabled: true, StreamKey: "events", MaxBatchSize: 20}, labels: localization.Consumer(nil)}
}

func telemetryRuleReplies() (bson.D, bson.D) {
	cfg := bson.M{"ruleKey": telemetryRule, "enabled": true, "triggerKind": "timed", "timing": bson.M{"mode": "interval", "time": "00:00", "timezone": "UTC", "intervalAmount": 1, "intervalUnit": "minutes"}}
	return testdb.Rows("notificationRuleConfigs", cfg), bson.D{{Key: "ok", Value: 1}, {Key: "value", Value: cfg}}
}

func TestTelemetryDrain(t *testing.T) {
	fail := testdb.Failure()
	rule, _ := telemetryRuleReplies()
	db := testdb.Offline(t, fail, rule, fail, offsetReply("4-1"), offsetReply("4-0"), fail)
	w := testWorker(db)
	w.cursors["stale"] = &telemetryCursor{}
	if err := w.drain(t.Context()); err == nil {
		t.Fatal("failed schedules")
	}
	if err := w.drain(t.Context()); err == nil || len(w.cursors) != 0 {
		t.Fatal(err, w.cursors)
	}
	if err := w.drain(t.Context()); err == nil || w.cursors["events"].offset != "4-0" {
		t.Fatal(err, w.cursors)
	}
	w.labels = localization.Consumer(func(context.Context, string, string, string) (localization.Bundle, error) {
		return localization.Bundle{}, errors.New("labels unavailable")
	})
	if err := w.drain(t.Context()); err == nil || err.Error() != "labels unavailable" {
		t.Fatal(err)
	}
}

func TestTelemetryCommitAndRetry(t *testing.T) {
	t.Setenv("ADMIN_STATS_ENABLED", "false")
	rule, saved := telemetryRuleReplies()
	none := testdb.Rows("users")
	fail := testdb.Failure()
	records := []redis.StreamRecord{{ID: "2-1", Payload: "{}"}, {ID: "2-2", Payload: "{"}}
	for _, tc := range []struct {
		name            string
		steps           []bson.D
		pending         bool
		failed, deleted bool
	}{
		{"not due", []bson.D{testdb.Rows("notificationRuleConfigs", bson.M{"ruleKey": telemetryRule})}, true, false, false},
		{"apply failed", []bson.D{rule, rule, saved, fail, saved}, true, true, false},
		{"delete failed", []bson.D{rule, rule, saved, none, offsetReply("2-2"), offsetReply("2-2"), saved}, true, true, true},
		{"committed", []bson.D{rule, rule, saved, none, offsetReply("2-2"), offsetReply("2-2"), saved}, true, false, true},
		{"queues only", []bson.D{rule, rule, saved, none, saved}, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			w := testWorker(db)
			cursor := &telemetryCursor{day: time.Now().UTC().Format(time.DateOnly), offset: "2-0"}
			w.cursors["events"] = cursor
			if tc.pending {
				cursor.pending = records
			} else {
				w.queues.Add(1)
			}
			deleted := false
			w.stream = fakeStream{remove: func(key string, ids []string) error {
				if key != "events" || !slices.Equal(ids, []string{"2-1", "2-2"}) {
					t.Fatal(key, ids)
				}
				deleted = true
				if tc.failed {
					return errors.New("delete failed")
				}
				return nil
			}}
			err := w.drain(t.Context())
			if (err != nil) != tc.failed || len(db.Commands) != len(tc.steps) || deleted != tc.deleted {
				t.Fatal(err, len(db.Commands), deleted)
			}
			if tc.pending && ((cursor.offset == "2-2") != (tc.deleted && !tc.failed) || (len(cursor.pending) == 0) != (tc.deleted && !tc.failed)) {
				t.Fatal(cursor)
			}
			if !tc.pending && cursor.queues != 1 {
				t.Fatal(cursor)
			}
		})
	}
}

func TestTelemetryReadLoop(t *testing.T) {
	for _, mode := range []string{"window", "cancel", "retry", "batch", "short", "idle", "unavailable"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				window := time.Second
				if mode == "short" {
					window = time.Microsecond
				}
				ctx, cancel := context.WithTimeout(t.Context(), window+window/2)
				defer cancel()
				rule, _ := telemetryRuleReplies()
				disabled := testdb.Rows("notificationRuleConfigs", bson.M{"ruleKey": telemetryRule})
				db := testdb.Offline(t)
				db.Respond = func(_ string, _ bson.M) bson.D {
					switch mode {
					case "idle":
						return testdb.Rows("notificationRuleConfigs")
					case "unavailable":
						return testdb.Failure()
					case "batch":
						return disabled
					default:
						return rule
					}
				}
				w := testWorker(db)
				c := &telemetryCursor{day: time.Now().UTC().Format(time.DateOnly), offset: "1-0"}
				w.cursors["events"] = c
				calls := 0
				w.stream = fakeStream{read: func(offsets map[string]string, n int, wait time.Duration) (map[string][]redis.StreamRecord, error) {
					calls++
					if n != 20 || wait != window || offsets["events"] != "1-0" {
						t.Fatalf("bad stream read %d %v %v", n, wait, offsets)
					}
					switch mode {
					case "batch":
						return map[string][]redis.StreamRecord{"events": {{ID: "2-0"}}, "gone": {{ID: "3-0"}}}, nil
					case "window":
						time.Sleep(wait)
						return nil, nil
					case "cancel":
						cancel()
					}
					return nil, errors.New("offline")
				}}
				w.run(ctx, window)
				want := map[string]int{"window": 2, "cancel": 1, "retry": 2, "batch": 1, "unavailable": 2}[mode]
				if calls != want || mode == "batch" && (len(c.pending) != 1 || c.pending[0].ID != "2-0" || len(w.cursors) != 1) {
					t.Fatal(calls, c)
				}
			})
		})
	}
}
