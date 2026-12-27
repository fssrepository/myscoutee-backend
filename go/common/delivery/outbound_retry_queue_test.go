package delivery

import (
	"context"
	"errors"
	"math"
	"strconv"
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func retryWrite(n int) bson.D {
	return bson.D{{Key: "ok", Value: 1}, {Key: "n", Value: n}, {Key: "nModified", Value: n}}
}
func retryFailure() bson.D {
	return bson.D{{Key: "ok", Value: 0}, {Key: "errmsg", Value: "storage unavailable"}}
}
func retryValue(row any) bson.D { return bson.D{{Key: "ok", Value: 1}, {Key: "value", Value: row}} }
func retryQueue(t *testing.T, replies ...bson.D) (*OutboundRetryQueue, *testdb.Mock) {
	t.Helper()
	f := testdb.Offline(t, replies...)
	return &OutboundRetryQueue{operation: "webhook-delivery", collection: f.DB.Collection("integrationWebhookRetries"), delay: time.Minute}, f
}

// RetryPolicyTest in Java includes the original request in the three attempts.
func TestWorkerBoundsAndRetrySchedule(t *testing.T) {
	t.Setenv("OUTBOUND_RETRY_INITIAL_DELAY_MS", "")
	t.Setenv("OUTBOUND_RETRY_MAX_WORKERS", "")
	w, err := NewWorker(t.Context())
	if err != nil || cap(w.slots) != 10 || w.delay != time.Minute {
		t.Fatal("unexpected defaults", err)
	}
	now := time.Unix(100, 0)
	q := OutboundRetryQueue{delay: w.delay}
	for _, tc := range []struct {
		attempt int
		failure error
		wait    time.Duration
	}{
		{1, errors.New("temporary"), time.Minute}, {2, errors.New("temporary"), 2 * time.Minute},
		{3, errors.New("temporary"), 0}, {99, errors.New("temporary"), 0}, {1, nil, 0}, {1, PermanentFailure, 0},
	} {
		next := q.next(tc.attempt, now, tc.failure)
		if tc.wait == 0 && next != nil || tc.wait > 0 && (next == nil || !next.Equal(now.Add(tc.wait))) {
			t.Fatalf("after %d attempts got %v", tc.attempt, next)
		}
	}
	maxDelay := int64(math.MaxInt64/time.Millisecond) / 2
	t.Setenv("OUTBOUND_RETRY_INITIAL_DELAY_MS", strconv.FormatInt(maxDelay, 10))
	bounded, err := NewWorker(t.Context())
	if err != nil || bounded.delay*2 <= 0 {
		t.Fatal("valid backoff limit", err)
	}
	for _, tc := range []struct{ workers, delay string }{
		{"0", "1"}, {"11", "1"}, {"invalid", "1"}, {"1", "0"}, {"1", "-1"}, {"1", "not a number"},
		{"1", strconv.FormatInt(maxDelay+1, 10)}, // doubling overflows time.Duration
	} {
		t.Setenv("OUTBOUND_RETRY_MAX_WORKERS", tc.workers)
		t.Setenv("OUTBOUND_RETRY_INITIAL_DELAY_MS", tc.delay)
		if w, err := NewWorker(t.Context()); err == nil || w != nil {
			t.Errorf("accepted workers=%s delay=%s", tc.workers, tc.delay)
		}
	}
}

func TestProducerCannotOverwriteAnExistingRetry(t *testing.T) {
	ctx := t.Context()
	now := time.Unix(100, 0).UTC()
	request := bson.M{"deliveryId": "event"}
	for _, tc := range []struct {
		name    string
		attempt int
		failure error
		state   string
		delay   time.Duration
	}{
		{"first failure", 1, errors.New("temporary"), "retry", time.Minute},
		{"second failure", 2, errors.New("temporary"), "retry", 2 * time.Minute},
		{"budget exhausted", 3, errors.New("temporary"), "failed", 0},
		{"permanent", 1, PermanentFailure, "failed", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q, f := retryQueue(t, retryWrite(0), retryWrite(0))
			if err := q.Failed(ctx, "event", request, nil, tc.failure, now, tc.attempt); err != nil {
				t.Fatal(err)
			}
			first := f.Commands[0].Lookup("updates", "0").Document()
			insert := first.Lookup("u", "$setOnInsert").Document()
			if !first.Lookup("upsert").Boolean() || first.Lookup("u", "$set").Type != 0 || insert.Lookup("attemptCount").AsInt64() != int64(tc.attempt) || insert.Lookup("status").StringValue() != tc.state {
				t.Fatal(first)
			}
			deadline := insert.Lookup("nextAttemptAt")
			if tc.delay == 0 && deadline.Type != bson.TypeNull || tc.delay > 0 && deadline.DateTime() != now.Add(tc.delay).UnixMilli() {
				t.Fatal(deadline)
			}
			handoff := f.Commands[1].Lookup("updates", "0").Document()
			filter := handoff.Lookup("q").Document()
			if filter.Lookup("claim").StringValue() != "original" || filter.Lookup("status").StringValue() != "running" || filter.Lookup("_id").StringValue() != "event" || handoff.Lookup("u", "$set", "attemptCount").Type != 0 {
				t.Fatal(handoff)
			}
		})
	}
	for _, tc := range []struct {
		id      string
		request bson.M
		attempt int
	}{{"", request, 1}, {"event", nil, 1}, {"event", request, 0}, {"event", request, 4}} {
		if (&OutboundRetryQueue{}).Failed(ctx, tc.id, tc.request, nil, errors.New("temporary"), now, tc.attempt) == nil {
			t.Fatal("invalid task accepted")
		}
	}
	for _, replies := range [][]bson.D{{retryFailure()}, {retryWrite(1), retryFailure()}} {
		q, f := retryQueue(t, replies...)
		if err := q.Failed(ctx, "event", request, nil, errors.New("temporary"), now, 1); err == nil || len(f.Commands) != len(replies) {
			t.Fatal("failed handoff ignored")
		}
	}
}

func TestDeferredAndCompletedDeliveries(t *testing.T) {
	ctx := t.Context()
	for _, tc := range []struct {
		name    string
		attempt int
		failure error
		status  string
		wait    time.Duration
		code    any
	}{
		{"success", 3, nil, "completed", 0, nil},
		{"temporary failure", 2, errors.New("private body"), "retry", 2 * time.Minute, "IllegalStateException"},
		{"final failure", 3, errors.New("private body"), "failed", 0, "IllegalStateException"},
		{"permanent failure", 2, PermanentFailure, "failed", 0, "PermanentFailure"},
		{"throttled", 3, Deferred(time.Second), "retry", time.Second, "Deferred"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			task := &OutboundRetryTask{ID: "event", Claim: "worker", AttemptCount: tc.attempt}
			q, f := retryQueue(t, retryWrite(1), retryValue(nil))
			q.send = func(_ context.Context, sent *OutboundRetryTask) error {
				if sent != task {
					t.Fatal("wrong task")
				}
				return tc.failure
			}
			if err := q.execute(ctx, task); err != nil {
				t.Fatal(err)
			}
			update := f.Commands[0].Lookup("updates", "0").Document()
			fields := update.Lookup("u", "$set").Document()
			if update.Lookup("q", "claim").StringValue() != "worker" || fields.Lookup("status").StringValue() != tc.status {
				t.Fatal(update)
			}
			if tc.code == nil && fields.Lookup("lastError").Type != bson.TypeNull || tc.code != nil && fields.Lookup("lastError").StringValue() != tc.code {
				t.Fatal("wrong error classification", fields)
			}
			if tc.wait == 0 {
				if update.Lookup("u", "$unset", "nextAttemptAt").Type == 0 {
					t.Fatal("terminal task rescheduled")
				}
			} else if fields.Lookup("nextAttemptAt").DateTime()-fields.Lookup("finishedAt").DateTime() != tc.wait.Milliseconds() {
				t.Fatal(fields)
			}
			if tc.code == "Deferred" {
				if len(f.Commands) != 1 || fields.Lookup("reportAt").Type != 0 || update.Lookup("u", "$inc", "attemptCount").AsInt64() != -1 {
					t.Fatal("throttle spent an attempt")
				}
			} else if len(f.Commands) != 2 || f.Commands[1].Lookup("query", "_id").StringValue() != "event" || fields.Lookup("reportAt").Type != bson.TypeDateTime {
				t.Fatal("missing outcome claim")
			}
		})
	}
}
func TestOriginalClaimIsSingleUse(t *testing.T) {
	ctx := t.Context()
	now := time.Unix(100, 0).UTC()
	duplicate := bson.D{{Key: "ok", Value: 1}, {Key: "writeErrors", Value: bson.A{bson.M{"index": 0, "code": 11000, "errmsg": "duplicate"}}}}
	for _, tc := range []struct {
		name            string
		reply           bson.D
		started, failed bool
	}{
		{"first producer", retryWrite(1), true, false},
		{"duplicate producer", duplicate, false, false},
		{"storage failure", retryFailure(), false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q, f := retryQueue(t, tc.reply)
			started, err := q.StartOriginal(ctx, "id", bson.M{"deliveryId": "id"}, nil, now)
			if started != tc.started || (err != nil) != tc.failed {
				t.Fatal(started, err)
			}
			row := f.Commands[0].Lookup("documents", "0").Document()
			if row.Lookup("claim").StringValue() != "original" || row.Lookup("attemptCount").AsInt64() != 1 || row.Lookup("status").StringValue() != "running" || row.Lookup("nextAttemptAt").DateTime() != now.Add(120*time.Second).UnixMilli() {
				t.Fatal(row)
			}
		})
	}
	q, f := retryQueue(t, retryWrite(1))
	if err := q.OriginalSucceeded(ctx, "id", now); err != nil {
		t.Fatal(err)
	}
	update := f.Commands[0].Lookup("updates", "0").Document()
	if update.Lookup("q", "claim").StringValue() != "original" || update.Lookup("u", "$set", "status").StringValue() != "completed" || update.Lookup("u", "$unset", "nextAttemptAt").Type == 0 {
		t.Fatal(update)
	}
	for _, tc := range []struct {
		reply          bson.D
		exists, failed bool
	}{
		{testdb.Rows("tasks", bson.M{"_id": "id"}), true, false},
		{testdb.Rows("tasks"), false, false},
		{retryFailure(), false, true},
	} {
		q, _ := retryQueue(t, tc.reply)
		if ok, err := q.Contains(ctx, "id"); ok != tc.exists || (err != nil) != tc.failed {
			t.Fatal(ok, err)
		}
	}
}

func TestCrashRecoveryCannotAllocateAFourthAttempt(t *testing.T) {
	now := time.Unix(100, 0).UTC()
	ctx := t.Context()
	for stop := 0; stop < 3; stop++ {
		replies := []bson.D{retryWrite(0), retryWrite(0), retryValue(nil)}
		replies[stop] = retryFailure()
		q, f := retryQueue(t, replies...)
		if got, err := q.claim(ctx, now); got != nil || err == nil || len(f.Commands) != stop+1 {
			t.Fatalf("claim continued after failure %d", stop)
		}
	}
	q, f := retryQueue(t, retryWrite(1), retryWrite(1), retryValue(OutboundRetryTask{ID: "event", AttemptCount: 3}))
	task, err := q.claim(ctx, now)
	if err != nil || task == nil || task.AttemptCount != 3 {
		t.Fatal(task, err)
	}
	expired := f.Commands[0].Lookup("updates", "0").Document()
	if expired.Lookup("q", "attemptCount", "$gte").AsInt64() != 3 || expired.Lookup("q", "nextAttemptAt", "$lte").DateTime() != now.UnixMilli() || expired.Lookup("u", "$set", "lastError").StringValue() != "OutcomeUnknown" || expired.Lookup("u", "$set", "status").StringValue() != "failed" {
		t.Fatal(expired)
	}
	reports := f.Commands[1].Lookup("updates", "0").Document()
	if reports.Lookup("q", "reportAttempts", "$gte").AsInt64() != 3 || reports.Lookup("u", "$unset", "reportAt").Type == 0 {
		t.Fatal(reports)
	}
	claim := f.Commands[2]
	if claim.Lookup("query", "attemptCount", "$lt").AsInt64() != 3 || claim.Lookup("update", "$inc", "attemptCount").AsInt64() != 1 || claim.Lookup("update", "$set", "claim").StringValue() == "" || claim.Lookup("update", "$set", "nextAttemptAt").DateTime() != now.Add(120*time.Second).UnixMilli() {
		t.Fatal(claim)
	}
}

func TestReportsRetryIndependentlyOfSending(t *testing.T) {
	task := &OutboundRetryTask{ID: "event", ReportClaim: "report", ReportAttempts: 1, Status: "completed"}
	for _, tc := range []struct {
		name    string
		attempt int
		result  error
		retry   bool
	}{
		{"done", 1, nil, false},
		{"try again", 1, errors.New("temporary"), true},
		{"final", 3, errors.New("temporary"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q, f := retryQueue(t, retryWrite(1))
			task.ReportAttempts = tc.attempt
			reports := 0
			q.report = func(_ context.Context, v *OutboundRetryTask) error {
				if v != task {
					t.Fatal("wrong report")
				}
				reports++
				return tc.result
			}
			q.send = func(context.Context, *OutboundRetryTask) error {
				t.Fatal("report retried the external delivery")
				return nil
			}
			if err := q.execute(t.Context(), task); err != nil || reports != 1 {
				t.Fatal(err, reports)
			}
			update := f.Commands[0].Lookup("updates", "0").Document()
			if update.Lookup("q", "reportClaim").StringValue() != "report" || update.Lookup("u", "$unset", "reportClaim").Type == 0 || (update.Lookup("u", "$set", "reportAt").Type == bson.TypeDateTime) != tc.retry || (update.Lookup("u", "$unset", "reportAt").Type != 0) == tc.retry {
				t.Fatal(update)
			}
		})
	}
}

func TestDeliveryOnlyReportsAfterItsOwnWrite(t *testing.T) {
	for _, tc := range []struct {
		name    string
		replies []bson.D
		reports int
		failed  bool
	}{
		{"lease lost", []bson.D{retryWrite(0)}, 0, false},
		{"save failed", []bson.D{retryFailure()}, 0, true},
		{"report claim failed", []bson.D{retryWrite(1), retryFailure()}, 0, true},
		{"report", []bson.D{retryWrite(1), retryValue(OutboundRetryTask{ID: "event", ReportClaim: "report", ReportAttempts: 1}), retryWrite(1)}, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q, f := retryQueue(t, tc.replies...)
			reports := 0
			q.report = func(context.Context, *OutboundRetryTask) error { reports++; return nil }
			q.send = func(context.Context, *OutboundRetryTask) error { return nil }
			err := q.execute(t.Context(), &OutboundRetryTask{ID: "event", AttemptCount: 2, Claim: "claim"})
			if (err != nil) != tc.failed || reports != tc.reports || len(f.Commands) != len(tc.replies) {
				t.Fatal(err, reports, len(f.Commands))
			}
		})
	}
}

func TestNextDuePicksEarlierSendOrReport(t *testing.T) {
	now := time.Unix(100, 0).UTC()
	late := now.Add(time.Hour)
	next := func(t time.Time) bson.D { return testdb.Rows("tasks", bson.M{"nextAttemptAt": t}) }
	report := func(t time.Time) bson.D { return testdb.Rows("tasks", bson.M{"reportAt": t}) }
	empty := testdb.Rows("tasks")
	for _, tc := range []struct {
		replies []bson.D
		want    time.Time
		failed  bool
	}{
		{[]bson.D{empty, empty}, time.Time{}, false},
		{[]bson.D{testdb.Rows("tasks", bson.M{"nextAttemptAt": nil}), report(now)}, now, false},
		{[]bson.D{next(now), report(late)}, now, false},
		{[]bson.D{next(late), report(now)}, now, false},
		{[]bson.D{empty, report(now)}, now, false},
		{[]bson.D{next(now), retryFailure()}, time.Time{}, true},
	} {
		q, f := retryQueue(t, tc.replies...)
		got, err := q.nextDue(t.Context())
		if !got.Equal(tc.want) || (err != nil) != tc.failed || len(f.Commands) != len(tc.replies) {
			t.Fatal(got, err)
		}
		if f.Commands[0].Lookup("filter", "status", "$in", "1").StringValue() != "running" || f.Commands[1].Lookup("filter", "status").Type != 0 {
			t.Fatal("report must include terminal deliveries")
		}
	}
}
