package service

import (
	"context"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	jobs "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/service"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func cancellationBox(t *testing.T, steps ...bson.D) jobs.Outbox {
	return jobs.Outbox{DB: payHistoryDB(t, steps...).DB, Routing: jobRouting()}
}

func emptyPaidUsers() bson.D { return bson.D{{Key: "ok", Value: 1}, {Key: "values", Value: bson.A{}}} }

func TestCancellationScopeAndQueue(t *testing.T) {
	ctx := t.Context()
	payments := LocalPayments{}
	for _, tc := range []struct {
		mode        string
		demo, valid bool
	}{{"", false, true}, {"DEMO", true, true}, {"REAL", false, true}, {"DEMO", false, false}, {"REAL", true, false}, {"bad", true, false}} {
		row := bson.M{"_id": "p", "auditKind": "payment", "cancellationSessionMode": tc.mode, "sourceId": "ev", "gatewayAuthorizationId": "private"}
		box := cancellationBox(t, payRows(row))
		box.Demo = tc.demo
		got, err := CancellationRecord(ctx, box, "p")
		if (err == nil) != tc.valid {
			t.Fatal(tc, err)
		}
		if tc.valid {
			view := CancellationView(got)
			if view["id"] != "p" || view["sourceId"] != "ev" || view["gatewayAuthorizationId"] != nil {
				t.Fatal(view)
			}
		}
	}
	for _, reply := range []bson.D{payRows(), payRows(bson.M{"auditKind": "refund"})} {
		if _, err := CancellationRecord(ctx, cancellationBox(t, reply), "p"); err == nil {
			t.Fatal("invalid payment accepted")
		}
	}
	if payments.Queue(ctx, jobs.Outbox{}, "", []string{"u"}, "actor") != nil || payments.Queue(ctx, jobs.Outbox{}, "ev", nil, "actor") != nil {
		t.Fatal("empty scope")
	}
	for _, mode := range []string{"REAL", "DEMO"} {
		db := testdb.Offline(t, testdb.Written(1))
		box := jobs.Outbox{DB: db.DB, Demo: mode == "DEMO"}
		if err := payments.Queue(ctx, box, "ev", []string{"u"}, "actor"); err != nil {
			t.Fatal(err)
		}
		if got := db.Commands[0].Lookup("updates", "0", "u", "0", "$set", "cancellationSessionMode").StringValue(); got != mode {
			t.Fatal(got)
		}
	}
}

func TestCancellationSubscriptions(t *testing.T) {
	fail, none, found := testdb.Failure(), payRows(), payRows(bson.M{"userId": "u"})
	rule := payRows(paymentJob(cancellationRule))
	for _, tc := range []struct {
		name, key     string
		steps         []bson.D
		failed, retry bool
	}{
		{"empty", "events", []bson.D{none}, false, false},
		{"probe", "events", []bson.D{fail}, true, false},
		{"rules", "events", []bson.D{found, fail}, true, false},
		{"events", "event", []bson.D{found, rule, none, none, none, found}, false, true},
		{"recheck", "payment", []bson.D{found, rule, none, fail}, true, false},
		{"pending", "payment", []bson.D{found, rule, fail, none}, true, false},
		{"wake", "payment", []bson.D{found, rule, found, found, none, none, none, none}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			subs := paymentSubscriptions{}
			WatchCancellations(subs, &jobs.NotificationRuleRegistry{DB: db.DB}, jobs.Outbox{DB: db.DB, Routing: jobRouting()}, false, nil)
			key := "event-cancellations"
			if tc.key == "payment" {
				key = "payment-cancellations"
			}
			next, err := subs[key].Run(t.Context())
			if (err != nil) != tc.failed || next.IsZero() == tc.retry || len(db.Commands) != len(tc.steps) {
				t.Fatal(next, err, len(db.Commands))
			}
		})
	}
}

func TestFinishCancellationJobs(t *testing.T) {
	t.Setenv("ADMIN_STATS_ENABLED", "false")
	cfg := paymentJob(cancellationRule)
	cfg["baseGroupId"] = "base"
	rule, saved := payRows(cfg), payValue(cfg)
	fail, none, w := testdb.Failure(), payRows(), testdb.Written(1)
	cancelled := bson.M{"sourceId": "ev", "cancellationSessionMode": "DEMO"}
	changed := bson.M{"sourceId": "changed", "paidTermsChangedAtIso": "stamp"}
	due := payRows(cancelled)
	for _, tc := range []struct {
		name   string
		steps  []bson.D
		failed bool
	}{
		{"events", []bson.D{fail}, true},
		{"payments", []bson.D{due, none, fail}, true},
		{"begin", []bson.D{due, none, none, fail}, true},
		{"idle", []bson.D{due, none, none, none}, false},
		{"deduplicate", []bson.D{due, payRows(cancelled, changed), none, rule, rule, saved, none, emptyPaidUsers(), due, w, emptyPaidUsers(), w, w, saved}, false},
		{"request", []bson.D{none, none, payRows(bson.M{"userId": "u"}), payRows(bson.M{"userId": "u", "workspaceGroupId": "ws"}), rule, rule, saved, saved}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			job := jobs.JobRule{Registry: &jobs.NotificationRuleRegistry{DB: db.DB}, Group: new("base"), Key: cancellationRule}
			err := FinishCancellations(t.Context(), job, jobs.Outbox{DB: db.DB, Routing: jobRouting()}, true, nil, LocalPayments{})
			if (err != nil) != tc.failed || len(db.Commands) != len(tc.steps) {
				t.Fatal(err, len(db.Commands))
			}
		})
	}
}

func TestCancelAndGrantFailures(t *testing.T) {
	ctx := t.Context()
	fail, none, w := testdb.Failure(), payRows(), testdb.Written(1)
	payments := LocalPayments{}
	for _, ev := range []bson.M{nil, {"sourceId": "ev"}} {
		if err := grantChangedTerms(ctx, jobs.Outbox{}, ev, payments); err == nil {
			t.Fatal("missing terms")
		}
	}
	event := bson.M{"sourceId": "ev", "paidTermsChangedAtIso": "stamp"}
	if err := grantChangedTerms(ctx, cancellationBox(t, w, fail), event, payments); err == nil {
		t.Fatal("missing user lookup error")
	}
	for _, ev := range []bson.M{nil, {"sourceId": "ev", "cancellationSessionMode": "DEMO"}} {
		if err := refundCancelledEvent(ctx, jobs.Outbox{}, ev, payments); err == nil {
			t.Fatal("invalid scope")
		}
	}
	for _, steps := range [][]bson.D{{fail}, {none, fail}, {none, emptyPaidUsers(), fail}, {payRows(bson.M{"_id": "p"}), fail, emptyPaidUsers(), none}} {
		if err := refundCancelledEvent(ctx, cancellationBox(t, steps...), event, payments); err == nil {
			t.Fatal("missing cancellation error")
		}
	}
}

func TestRequestedCancellation(t *testing.T) {
	ctx := t.Context()
	payments := LocalPayments{}
	for _, row := range []bson.M{nil, {"userId": "u"}, {"sourceId": "ev", "userId": "u", "cancellationReason": "event-member-removed"}, {"sourceId": "ev", "userId": "u", "cancellationSessionMode": "DEMO"}} {
		if err := finishRequestedCancellation(ctx, jobs.Outbox{}, row, nil, payments); err == nil {
			t.Fatal(row)
		}
	}
	p := bson.M{"_id": "p", "userId": "u", "sourceId": "asset", "fulfillmentKind": "client", "contextEventId": "ev", "cancellationReason": "event-member-removed", "cancellationRequestedBy": "admin", "amount": 10.0, "refundedAmount": 10.0, "bookingStatus": "cancelled"}
	fail, none, w := testdb.Failure(), payRows(), testdb.Written(1)
	member, actor := payRows(bson.M{"status": "accepted"}), payRows(bson.M{"userId": "admin"})
	if err := finishRequestedCancellation(ctx, cancellationBox(t, fail), p, nil, payments); err == nil {
		t.Fatal("missing payment error")
	}
	for _, tc := range []struct {
		name    string
		steps   []bson.D
		success bool
	}{
		{"member", []bson.D{fail}, false}, {"actor", []bson.D{member, fail}, false}, {"remove", []bson.D{member, actor}, false},
		{"eligibility", []bson.D{none, fail}, false}, {"event", []bson.D{payRows(bson.M{"status": "deleted"}), emptyPaidUsers(), fail}, false},
		{"notify", []bson.D{none, emptyPaidUsers(), w, fail}, false},
		{"acknowledge", []bson.D{member, actor, emptyPaidUsers(), w, payRows(bson.M{"userId": "u", "blockedUserIds": bson.A{"u"}}), w}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			steps := append([]bson.D{payRows(p), none}, tc.steps...)
			db := testdb.Offline(t, steps...)
			remove := func(_ context.Context, _ jobs.Outbox, user bson.M, id, uid string) int {
				if user["userId"] != "admin" || id != "ev" || uid != "u" {
					t.Fatal(user, id, uid)
				}
				if tc.name == "remove" {
					return 409
				}
				return 200
			}
			err := finishRequestedCancellation(ctx, jobs.Outbox{DB: db.DB}, p, remove, payments)
			if (err == nil) != tc.success || len(db.Commands) != len(steps) {
				t.Fatal(err, len(db.Commands))
			}
			if tc.success && db.Commands[len(steps)-1].Lookup("update").StringValue() != "payments" {
				t.Fatal("missing acknowledgement")
			}
		})
	}
}

func TestRequestParticipantCancellation(t *testing.T) {
	p := refundPayment()
	p["eventChangeRefundEligible"] = true
	history := refundRequestRow("approved")
	for _, tc := range []struct {
		steps []bson.D
		want  int
	}{
		{[]bson.D{testdb.Failure()}, 503}, {[]bson.D{payRows()}, 409}, {[]bson.D{payRows(p), payRows()}, 404},
		{append([]bson.D{payRows(p), payRows(p), payRows(history)}, refundReadback(p)...), 200},
	} {
		if status := RequestParticipantCancellation(t.Context(), cancellationBox(t, tc.steps...), "asset-1", "nova"); status != tc.want {
			t.Fatal(status, tc.want)
		}
	}
}

func TestCancellationOutboxKeepsDedicatedMode(t *testing.T) {
	if cancellationOutbox(jobs.Outbox{}, bson.M{"cancellationSessionMode": "DEMO"}, false).Demo {
		t.Fatal("dedicated database changed mode")
	}
}
