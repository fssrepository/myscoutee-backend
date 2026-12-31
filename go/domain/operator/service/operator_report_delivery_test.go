package service

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/domain/registry"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func reportCount(n int) bson.D { return opRows(bson.M{"n": n}) }
func TestOperatorReportPage(t *testing.T) {
	ctx := t.Context()
	row, none, fail := opRows(registeredOperator()), opRows(), testdb.Failure()
	for _, tc := range []struct {
		kind       ReportKind
		page, size string
	}{{0, "bad", ""}, {RevenueReports, "1000001", ""}, {0, "", "0"}, {0, "", "101"}} {
		if _, code := (OperatorRegistry{}).Reports(ctx, tc.kind, "", tc.page, tc.size); code != 400 {
			t.Fatal(tc, code)
		}
	}
	for _, tc := range []struct {
		name         string
		kind         ReportKind
		status, page string
		steps        []bson.D
		want         int
	}{
		{"disabled", 0, "", "", []bson.D{none}, 409}, {"dormant", RevenueReports, "", "", []bson.D{none}, 409}, {"blocked", RevenueReports, "", "", []bson.D{row}, 503},
		{"invalid", 0, "?", "", []bson.D{row}, 400}, {"count", 0, "", "", []bson.D{row, fail}, 503},
		{"aggregate", 0, "", "", []bson.D{row, reportCount(1), fail}, 503},
		{"decode", 0, "", "", []bson.D{row, reportCount(1), opRows(bson.M{})}, 503},
		{"cursor", 0, "", "", []bson.D{row, reportCount(1), badOperatorCursor(), fail, testdb.Written(1)}, 503},
		{"empty", 0, "", "", []bson.D{row, reportCount(0)}, 200},
		{"first", 0, "", "", []bson.D{row, reportCount(1), opRows(monthReport("2025-02"))}, 200},
		{"page", RevenueReports, " pending ", "1", []bson.D{row, reportCount(27), opRows(bson.M{"currencies": bson.A{bson.M{"currencyCode": "EUR"}}})}, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := &fakeNetwork{}
			if tc.name == "blocked" {
				n.verifyErr = registry.ErrTrust
			}
			s, db := operatorDB(t, n, tc.steps...)
			if tc.name == "decode" {
				rejectOperatorDocument(&s, 1)
			}
			got, code := s.Reports(ctx, tc.kind, tc.status, tc.page, "")
			if code != tc.want || len(db.Commands) != len(tc.steps) {
				t.Fatal(code, got, len(db.Commands))
			}
			if tc.name == "first" && got["items"].([]bson.M)[0]["qualifiedMauCount"] != int64(1) {
				t.Fatal(got)
			}
			if tc.name == "page" {
				cmd := db.Commands[2]
				if got["totalPages"] != int64(2) || cmd.Lookup("pipeline", "0", "$match", "status").StringValue() != "PENDING" || cmd.Lookup("pipeline", "3", "$group", "items", "$lastN", "n").AsInt64() != 2 {
					t.Fatal(got, cmd)
				}
			}
		})
	}
}

func TestOperatorRequeue(t *testing.T) {
	ctx := t.Context()
	row, none, fail := opRows(registeredOperator()), opRows(), testdb.Failure()
	item := monthReport("2025-02")
	item["status"] = "BLOCKED"
	id := "abcdef0123456789abcdef01"
	invalid := opRows(bson.M{"status": "BLOCKED"})
	for _, tc := range []struct {
		name  string
		kind  ReportKind
		raw   string
		steps []bson.D
		want  int
	}{
		{"disabled", 0, id, []bson.D{none}, 409}, {"dormant", RevenueReports, id, []bson.D{none}, 409}, {"blocked", RevenueReports, id, []bson.D{row}, 503},
		{"id", 0, "x", []bson.D{row}, 400}, {"case", 0, strings.ToUpper(id), []bson.D{row}, 400}, {"absent", 0, id, []bson.D{row, none}, 404}, {"read", 0, id, []bson.D{row, fail}, 503},
		{"pending", 0, id, []bson.D{row, opRows(monthReport("2025-02"))}, 409}, {"invalid", 0, id, []bson.D{row, invalid}, 409}, {"invalid revenue", RevenueReports, id, []bson.D{row, invalid}, 409},
		{"write", 0, id, []bson.D{row, opRows(item), fail}, 409}, {"retry", 0, id, []bson.D{row, opRows(item), testdb.Written(1)}, 200},
	} {
		n := &fakeNetwork{}
		if tc.name == "blocked" {
			n.verifyErr = registry.ErrTrust
		}
		s, db := operatorDB(t, n, tc.steps...)
		got, code := s.Requeue(ctx, tc.kind, tc.raw)
		if code != tc.want || len(db.Commands) != len(tc.steps) || code == 200 && got["status"] != "PENDING" {
			t.Fatal(tc.name, got, code, len(db.Commands))
		}
	}
}

func TestOperatorReportVersions(t *testing.T) {
	ctx := t.Context()
	s, _ := operatorDB(t, nil, testdb.Written(0))
	for _, version := range []any{nil, int64(math.MaxInt64)} {
		if err := s.saveReport(ctx, mauCollection, bson.M{"version": version}); err != registry.ErrState {
			t.Fatal(err)
		}
	}
	d := bson.M{"version": int64(4)}
	if err := s.saveReport(ctx, mauCollection, d); !errors.Is(err, mongo.ErrNoDocuments) || d["version"] != int64(4) {
		t.Fatal(d, err)
	}
	if retryDelay(0, 0) != time.Minute || retryDelay(time.Hour, 10) != 24*time.Hour || retryDelay(time.Second, 4) != 8*time.Second {
		t.Fatal("backoff")
	}
}

func TestPendingReports(t *testing.T) {
	ctx := t.Context()
	n := &fakeNetwork{}
	future := bson.M{"nextRetryAt": "2099-01-01T00:00:00Z"}
	rows := opRows(future, bson.M{"nextRetryAt": "2001-01-01T00:00:00Z"}, bson.M{})
	for _, tc := range []struct {
		name         string
		steps        []bson.D
		force        bool
		limit, count int
		failed       bool
	}{
		{"decode", []bson.D{rows}, false, 5, 0, true}, {"cursor", []bson.D{badOperatorCursor(), testdb.Failure(), testdb.Written(1)}, false, 5, 0, true},
		{"due", []bson.D{rows}, false, 5, 2, false}, {"forced", []bson.D{rows}, true, 1, 1, false},
	} {
		s, _ := operatorDB(t, n, tc.steps...)
		if tc.name == "decode" {
			rejectOperatorDocument(&s, 0)
		}
		count := 0
		err := s.pendingReports(ctx, n, mauCollection, tc.force, tc.limit, func(v bson.M) error {
			if (v["nextRetryAt"] == future["nextRetryAt"]) != tc.force {
				t.Fatal(tc.name, v)
			}
			count++
			return nil
		})
		if (err != nil) != tc.failed || count != tc.count {
			t.Fatal(tc.name, count, err)
		}
	}
}

func TestMeasurementFailureState(t *testing.T) {
	ctx := t.Context()
	n := &fakeNetwork{}
	d := monthReport("2025-02")
	for _, v := range []bson.M{{"status": "ACCEPTED"}, {"status": "PENDING", "version": 2}} {
		s, db := operatorDB(t, n, opRows(v))
		if err := s.measurementFailure(ctx, n, d, registry.ErrInput); err != nil || len(db.Commands) != 1 {
			t.Fatal(v, err)
		}
	}
	for _, tc := range []struct {
		err   error
		retry bool
		code  string
	}{
		{registry.ErrProtocol, false, "INVALID_QMAU_RECEIPT"}, {registry.ErrState, false, "INVALID_QMAU_RECEIPT"}, {mongo.ErrNoDocuments, true, "MEASUREMENT_PERSISTENCE_RETRY"},
		{&registry.HTTPError{Status: 400}, false, "MEASUREMENT_REJECTED"}, {&registry.HTTPError{Status: 429, Code: "rate"}, true, "rate"},
	} {
		s, db := operatorDB(t, n, opRows(d), testdb.Written(1))
		s.Labels = operatorLabels(t)
		if err := s.measurementFailure(ctx, n, d, tc.err); err != nil {
			t.Fatal(err)
		}
		saved := db.Commands[1].Lookup("updates", "0", "u").Document()
		if saved.Lookup("lastFailure", "code").StringValue() != tc.code || saved.Lookup("nextRetryAt").IsZero() == tc.retry || (saved.Lookup("status").StringValue() == "BLOCKED") == tc.retry {
			t.Fatal(tc, saved)
		}
	}
	for _, status := range []int{0, 408, 425, 429, 500} {
		if !retryableStatus(status) {
			t.Fatal(status)
		}
	}
}

func TestMeasurementSync(t *testing.T) {
	ctx := t.Context()
	s := OperatorRegistry{Labels: operatorLabels(t)}
	measuring.Store(true)
	busy := s.SynchronizeMeasurements(ctx, false)
	measuring.Store(false)
	if busy["state"] != "BUSY" {
		t.Fatal(busy)
	}
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		row, none, fail, ok := opRows(registeredOperator()), opRows(), testdb.Failure(), testdb.Written(1)
		months := reportMonths(time.Now().UTC())
		pending, batch := opRows(months...), opRows(months[0])
		zero := reportCount(0)
		for _, tc := range []struct {
			name  string
			steps []bson.D
			want  string
		}{
			{"disabled", []bson.D{none}, "DORMANT"}, {"read", []bson.D{fail}, "ERROR"},
			{"materialize", []bson.D{row, fail}, "ERROR"}, {"find", []bson.D{row, pending, fail}, "ERROR"},
			{"delivery", []bson.D{row, pending, batch, fail, fail}, "ERROR"},
			{"count", []bson.D{row, pending, none, fail}, "ERROR"},
			{"blocked", []bson.D{row, pending, none, zero, reportCount(1)}, "BLOCKED"},
			{"retry", []bson.D{row, pending, batch, fail, batch, ok, reportCount(1), zero}, "ERROR"},
			{"accepted", []bson.D{row, pending, batch, ok, ok, pending, none, zero, zero}, "READY"},
		} {
			s, db := operatorDB(t, &fakeNetwork{}, tc.steps...)
			s.Labels = operatorLabels(t)
			got := s.SynchronizeMeasurements(ctx, true)
			if got["state"] != tc.want || len(db.Commands) != len(tc.steps) || tc.name == "accepted" && got["accepted"] != 1 {
				t.Fatal(tc.name, got, len(db.Commands))
			}
		}
	})
}

func TestOperatorReportSchedule(t *testing.T) {
	for _, key := range []string{"MEASUREMENT", "REVENUE"} {
		t.Setenv("OPERATOR_"+key+"_REPORTER_INITIAL_DELAY_MS", "-1")
		t.Setenv("OPERATOR_"+key+"_REPORTER_DELAY_MS", "0")
	}
	t.Setenv("OPERATOR_REVENUE_REPORTER_INITIAL_DELAY_MS", "")
	t.Setenv("OPERATOR_SAMPLE_REPORTER_INITIAL_DELAY_MS", "0")
	t.Setenv("OPERATOR_SAMPLE_REPORTER_DELAY_MS", "50000")
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		s, db := operatorDB(t, nil, opRows(), testdb.Failure())
		s.Labels = operatorLabels(t)
		s.Config.Demo = true
		s.StartReports(ctx)
		s.Config.Demo = false
		s.StartReports(ctx)
		calls := 0
		s.schedule(ctx, "SAMPLE", 1, func(_ OperatorRegistry, _ context.Context, force bool) bson.M {
			calls++
			return bson.M{"state": "BLOCKED"}
		})
		time.Sleep(91 * time.Second)
		cancel()
		synctest.Wait()
		if calls != 2 || len(db.Commands) != 2 {
			t.Fatal(calls, len(db.Commands))
		}
	})
}
