package delivery

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	changes "github.com/fssrepository/myscoutee-base/server/go/common/config/mongo"
	"github.com/fssrepository/myscoutee-base/server/go/common/util"
	jobs "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/service"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func retryWorker(t *testing.T) *OutboundRetryWorker {
	t.Helper()
	t.Setenv("OUTBOUND_RETRY_INITIAL_DELAY_MS", "60000")
	t.Setenv("OUTBOUND_RETRY_MAX_WORKERS", "1")
	w, err := NewWorker(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func TestWorkerChecksCurrentRuleBeforeDelivery(t *testing.T) {
	enabled := testdb.Rows("notificationRuleConfigs", bson.M{"enabled": true})
	disabled := testdb.Rows("notificationRuleConfigs", bson.M{"enabled": false})
	for _, tc := range []struct {
		name         string
		rules        []bson.D
		send, failed bool
	}{
		{"no job", nil, true, false},
		{"rule deleted", []bson.D{testdb.Rows("notificationRuleConfigs")}, false, false},
		{"missing flag", []bson.D{testdb.Rows("notificationRuleConfigs", bson.M{})}, false, false},
		{"disabled", []bson.D{disabled}, false, false},
		{"second rule enabled", []bson.D{disabled, enabled}, true, false},
		{"read failed", []bson.D{retryFailure()}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := testdb.Offline(t, append([]bson.D{retryWrite(1)}, tc.rules...)...)
			task := &OutboundRetryTask{}
			for i := range tc.rules {
				task.Jobs = append(task.Jobs, JobRun{RuleKey: []string{"first", "second"}[i]})
			}
			sent := 0
			send := func(_ context.Context, v *OutboundRetryTask) error {
				if v != task {
					t.Fatal("wrong task")
				}
				sent++
				return nil
			}
			q, err := retryWorker(t).Register(&changes.Changes{}, &jobs.NotificationRuleRegistry{DB: f.DB}, "tasks", "deliver", send, nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(task.Jobs) == 0 {
				if err := q.report(t.Context(), task); err != nil {
					t.Fatal("optional result handler", err)
				}
			}
			err = q.send(t.Context(), task)
			if len(f.Commands) != 1+len(tc.rules) || (sent == 1) != tc.send || sent > 1 {
				t.Fatal(sent, len(f.Commands))
			}
			if tc.failed {
				if err == nil || errors.Is(err, Deferred(time.Minute)) {
					t.Fatal("failed rule lookup treated as disabled")
				}
			} else if tc.send {
				if err != nil {
					t.Fatal(err)
				}
			} else if !errors.Is(err, Deferred(time.Minute)) || err.Error() != "delivery deferred" {
				t.Fatal(err)
			}
		})
	}
}

func TestWorkerReportsOutcomesToOriginalRun(t *testing.T) {
	now := util.ISO(time.Now().Add(-time.Minute))
	runs := []JobRun{{RuleKey: "no-start"}, {RuleKey: "job", StartedAtISO: now}}
	for _, tc := range []struct {
		name                                        string
		indexFailure, reportFailure, historyFailure bool
		replies                                     []bson.D
	}{
		{"index", true, false, false, []bson.D{retryFailure()}},
		{"delivery status", false, true, false, []bson.D{retryWrite(1)}},
		{"history", false, false, true, []bson.D{retryWrite(1), retryFailure()}},
		{"completed", false, false, false, []bson.D{retryWrite(1), retryWrite(1), retryValue(nil)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := testdb.Offline(t, tc.replies...)
			reported := 0
			outcome := func(context.Context, *OutboundRetryTask) error {
				reported++
				if tc.reportFailure {
					return errors.New("report failed")
				}
				return nil
			}
			q, err := retryWorker(t).Register(&changes.Changes{}, &jobs.NotificationRuleRegistry{DB: f.DB}, "tasks", "deliver", nil, outcome)
			if (err != nil) != tc.indexFailure {
				t.Fatal(err)
			}
			if tc.indexFailure {
				return
			}
			err = q.report(t.Context(), &OutboundRetryTask{Status: "completed", AttemptCount: 2, Jobs: runs})
			if (err != nil) != (tc.reportFailure || tc.historyFailure) || reported != 1 || len(f.Commands) != len(tc.replies) {
				t.Fatal(err, reported, len(f.Commands))
			}
			if err == nil {
				filter := f.Commands[2].Lookup("query").Document()
				if filter.Lookup("ruleKey").StringValue() != "job" || filter.Lookup("runState.startedAtIso").StringValue() != now || filter.Lookup("$or", "1", "runState.lastRetryAttempt", "$lt").AsInt64() != 2 {
					t.Fatal("outcome not bound to the original run", filter)
				}
			}
		})
	}
}

func TestWorkerDoesNotClaimWhileBusy(t *testing.T) {
	w := retryWorker(t)
	w.slots <- struct{}{}
	empty := testdb.Rows("tasks")
	late := time.Now().UTC().Truncate(time.Second).Add(time.Hour)
	for _, tc := range []struct {
		replies []bson.D
		failed  bool
		expect  string
	}{
		{[]bson.D{empty, empty}, false, "idle"},
		{[]bson.D{retryFailure()}, true, "idle"},
		{[]bson.D{testdb.Rows("tasks", bson.M{"nextAttemptAt": time.Unix(100, 0)}), empty}, false, "soon"},
		{[]bson.D{empty, testdb.Rows("tasks", bson.M{"reportAt": late})}, false, "later"},
	} {
		q, f := retryQueue(t, tc.replies...)
		before := time.Now()
		next, err := w.drain(t.Context(), q)
		if (err != nil) != tc.failed || len(f.Commands) != len(tc.replies) || len(w.slots) != 1 || f.Commands[0].Lookup("find").Type == 0 {
			t.Fatal(err, len(f.Commands))
		}
		switch tc.expect {
		case "idle":
			if !next.IsZero() {
				t.Fatal(next)
			}
		case "soon":
			if next.Before(before.Add(time.Second)) || next.After(time.Now().Add(time.Second)) {
				t.Fatal(next)
			}
		case "later":
			if !next.Equal(late) {
				t.Fatal(next)
			}
		}
	}
}

func TestWorkerReleasesSlotOnEmptyOrFailedClaim(t *testing.T) {
	w := retryWorker(t)
	for _, replies := range [][]bson.D{
		{retryFailure()},
		{retryWrite(0), retryWrite(0), retryValue(nil), retryFailure()},
		{retryWrite(0), retryWrite(0), retryValue(nil), retryValue(nil), testdb.Rows("tasks"), testdb.Rows("tasks")},
	} {
		q, f := retryQueue(t, replies...)
		next, err := w.drain(t.Context(), q)
		if (err != nil) != (len(replies) < 6) || !next.IsZero() || len(w.slots) != 0 || len(f.Commands) != len(replies) {
			t.Fatal(err, next, len(w.slots), len(f.Commands))
		}
	}
}

func TestWorkerReleasesSlotAfterDelivery(t *testing.T) {
	for _, write := range []bson.D{retryWrite(0), retryFailure(), nil} {
		w := retryWorker(t)
		workerCtx, stop := context.WithCancel(t.Context())
		t.Cleanup(stop)
		w.ctx = workerCtx
		task := OutboundRetryTask{ID: "event", Claim: "worker", AttemptCount: 2}
		q, f := retryQueue(t, retryWrite(0), retryWrite(0), retryValue(task), testdb.Rows("tasks"), testdb.Rows("tasks"), write)
		// Keep the worker busy until the scheduler finishes its next-due reads.
		resume := make(chan struct{})
		q.send = func(_ context.Context, got *OutboundRetryTask) error {
			<-resume
			if write == nil {
				stop()
			}
			if got.ID != task.ID || got.AttemptCount != 2 {
				t.Error("wrong claimed task")
			}
			return nil
		}
		next, err := w.drain(t.Context(), q)
		close(resume)
		if err != nil || !next.IsZero() {
			t.Fatal(next, err)
		}
		select {
		case w.slots <- struct{}{}:
			<-w.slots
		case <-time.After(5 * time.Second):
			t.Fatal("worker did not release slot")
		}
		if write == nil {
			// The command monitor can observe the pending write before the
			// MongoDB driver reports cancellation. It must not claim a report.
			if !errors.Is(workerCtx.Err(), context.Canceled) || len(f.Commands) > 6 {
				t.Fatal("continued after shutdown")
			}
			continue
		}
		if len(f.Commands) != 6 || f.Commands[5].Lookup("updates", "0", "q", "claim").StringValue() != "worker" {
			t.Fatal("lost worker outcome")
		}
	}
}

// On restart, the worker must query existing work before any new writes.
// Hold the first incoming event while the startup reconciliation runs.
func TestWorkerReconcilesPendingTasksOnSubscription(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		stream := &changes.Changes{}
		notifications := 0
		stream.Watch(changes.Subscription{Name: "test-feed", Collections: []string{"tasks"},
			BeforeWakeup: func() {
				notifications++
				if notifications == 2 {
					<-ctx.Done()
				}
			},
			Run: func(context.Context) (time.Time, error) { return time.Time{}, nil },
		})
		event := bson.M{"_id": bson.M{"_data": "event"}, "operationType": "insert", "ns": bson.M{"coll": "tasks"}}
		empty := testdb.Rows("tasks")
		f := testdb.Offline(t, retryWrite(1), testdb.Rows("$cmd.aggregate", event), retryWrite(0), retryWrite(0), retryValue(nil), retryValue(nil), empty, empty)
		w := retryWorker(t)
		if _, err := w.Register(stream, &jobs.NotificationRuleRegistry{DB: f.DB}, "tasks", "deliver", nil, nil); err != nil {
			t.Fatal(err)
		}
		stream.Start(ctx, f.DB)
		synctest.Wait()
		time.Sleep(30 * time.Millisecond)
		synctest.Wait()
		if notifications != 2 || len(f.Commands) != 8 {
			t.Fatal("missing startup scan", notifications, len(f.Commands))
		}
		if f.Commands[4].Lookup("query", "operation").StringValue() != "deliver" || f.Commands[5].Lookup("query", "reportAt").Type != bson.TypeEmbeddedDocument {
			t.Fatal("startup did not check both deliveries and reports")
		}
		cancel()
		synctest.Wait()
	})
}

func TestStoppedWorkerSkipsClaim(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	stop()
	w := retryWorker(t)
	q, f := retryQueue(t)
	next, err := w.drain(ctx, q)
	for _, cmd := range f.Commands {
		if cmd.Lookup("find").Type == 0 {
			t.Fatal("attempted claim after shutdown", cmd)
		}
	}
	if !errors.Is(err, context.Canceled) || !next.IsZero() || len(w.slots) != 0 {
		t.Fatal(err, next, len(f.Commands), len(w.slots))
	}
}
