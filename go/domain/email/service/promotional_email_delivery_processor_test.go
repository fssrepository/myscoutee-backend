package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	changes "github.com/fssrepository/myscoutee-base/server/go/common/config/mongo"
	"github.com/fssrepository/myscoutee-base/server/go/common/util"
	"github.com/fssrepository/myscoutee-base/server/go/domain/email/api"
	localization "github.com/fssrepository/myscoutee-base/server/go/domain/localization/service"
	jobs "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/service"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func timedRule(key string) bson.M {
	return bson.M{"ruleKey": key, "enabled": true, "triggerKind": "timed", "timing": bson.M{"mode": "interval", "time": "00:00", "timezone": "UTC", "intervalAmount": 1, "intervalUnit": "minutes"}}
}
func ruleRows(rows ...bson.M) bson.D { return testdb.Rows("notificationRuleConfigs", rows...) }

func TestInterruptedEmailDeadline(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	for _, stamp := range []string{"", "invalid", util.ISO(now.Add(-3 * time.Minute)), util.ISO(now)} {
		db := testdb.Offline(t, testdb.Rows("emailOutbox", bson.M{"updatedDate": stamp}), testdb.Written(1))
		due, err := interruptedDeadline(t.Context(), db.DB, now)
		if err != nil || !due.Equal(now.Add(2*time.Minute)) {
			t.Fatal(due, err)
		}
		if stamp == util.ISO(now) {
			if len(db.Commands) != 1 {
				t.Fatal("active job marked stale")
			}
			continue
		}
		write := db.Commands[1].Lookup("updates", "0").Document()
		if write.Lookup("u", "$set", "status").StringValue() != "UNKNOWN" || write.Lookup("q", "status").StringValue() != "SENDING" {
			t.Fatal(write)
		}
		switch stamp {
		case "":
			if write.Lookup("q", "updatedDate", "$in", "1").StringValue() != "" {
				t.Fatal(write)
			}
		case "invalid":
			if write.Lookup("q", "updatedDate").StringValue() != stamp {
				t.Fatal(write)
			}
		default:
			if write.Lookup("q", "updatedDate", "$lte").StringValue() != util.ISO(now.Add(-2*time.Minute)) {
				t.Fatal(write)
			}
		}
	}
}

func TestDeliverySchedule(t *testing.T) {
	t.Setenv("ADMIN_STATS_ENABLED", "false")
	t.Setenv("EMAIL_ENABLED", "false")
	WatchDeliveries(nil, nil, nil)
	t.Setenv("EMAIL_ENABLED", "true")
	WatchDeliveries(&changes.Changes{}, nil, nil)
	t.Setenv("EMAIL_PROVIDER", "noop")
	t.Setenv("EMAIL_PROMOTIONS_DELIVERY_BATCH_SIZE", "invalid")
	now := time.Now().UTC().Truncate(time.Millisecond)
	queue := func(at time.Time) bson.D { return testdb.Rows("emailOutbox", bson.M{"scheduledAt": util.ISO(at)}) }
	sending := testdb.Rows("emailOutbox", bson.M{"updatedDate": util.ISO(now)})
	first, later := queue(now.Add(-time.Hour)), queue(now.Add(time.Hour))
	empty, fail := testdb.Rows("emailOutbox"), testdb.Failure()
	cfg := timedRule(deliveryRule)
	rule, saved := ruleRows(cfg), previousTask(cfg)
	for _, tc := range []struct {
		name   string
		steps  []bson.D
		failed bool
		delay  time.Duration
	}{
		{"recovery", []bson.D{fail}, true, 0},
		{"schedule", []bson.D{empty, fail}, true, 0},
		{"idle", []bson.D{empty, empty}, false, 0},
		{"future", []bson.D{empty, later}, false, time.Hour},
		{"recover first", []bson.D{sending, later}, false, 2 * time.Minute},
		{"delivery first", []bson.D{sending, queue(now.Add(time.Minute))}, false, time.Minute},
		{"rules", []bson.D{empty, first, fail}, true, 0},
		{"begin", []bson.D{empty, first, rule, fail}, true, 0},
		{"disabled", []bson.D{empty, first, ruleRows(bson.M{"ruleKey": deliveryRule}), later}, false, time.Hour},
		{"find", []bson.D{empty, first, rule, rule, saved, fail, saved}, true, 0},
		{"finish", []bson.D{empty, first, rule, rule, saved, empty, fail}, true, 0},
		{"drained", []bson.D{empty, first, ruleRows(), empty}, false, 0},
		{"retry", []bson.D{empty, first, rule, rule, saved, empty, saved, first}, false, time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "retry" {
				t.Setenv("EMAIL_PROMOTIONS_DELIVERY_BATCH_SIZE", "0")
			}
			db := testdb.Offline(t, tc.steps...)
			next, err := deliverySubscription(&jobs.NotificationRuleRegistry{DB: db.DB}, localization.Consumer(nil)).Run(t.Context())
			if (err != nil) != tc.failed || len(db.Commands) != len(tc.steps) {
				t.Fatal(next, err, len(db.Commands))
			}
			if tc.delay != 0 && (next.Before(now.Add(tc.delay)) || next.After(time.Now().Add(tc.delay))) {
				t.Fatal(tc.name, next)
			}
			if tc.name == "retry" && db.Commands[5].Lookup("limit").AsInt64() != 1 {
				t.Fatal(db.Commands)
			}
		})
	}
}

func TestSendPending(t *testing.T) {
	id := bson.NewObjectID()
	pending := testdb.Rows("emailOutbox", bson.M{"_id": id})
	fail := testdb.Failure()
	for _, steps := range [][]bson.D{{fail}, {pending, fail}, {pending, previousTask(nil)}} {
		db := testdb.Offline(t, steps...)
		err := sendPending(t.Context(), jobs.JobRule{Registry: &jobs.NotificationRuleRegistry{DB: db.DB}}, nil, 3, "error")
		if (err == nil) != (len(steps) == 2 && steps[1][0].Value == 1) {
			t.Fatal(err)
		}
	}
	row := previousTask(bson.M{"recipientEmail": " user@example.invalid ", "templateVariables": bson.M{"product_name": "App"}, "subject": "Subject"})
	for _, tc := range []struct {
		status, msg string
		result      api.EmailSendResult
		err         error
		writeFail   bool
	}{
		{"UNKNOWN", "failure", api.EmailSendResult{}, errors.New("offline"), false},
		{"UNKNOWN", "timeout", api.Unknown(" timeout "), nil, false},
		{"UNSUBSCRIBED", "", api.Unsubscribed(), nil, false},
		{"SENT", "", api.EmailSendResult{Accepted: true, ProviderMessageID: " msg "}, nil, false},
		{"FAILED", "invalid", api.EmailSendResult{ErrorMessage: " invalid "}, nil, false},
		{"FAILED", "", api.EmailSendResult{}, nil, true},
	} {
		write := testdb.Written(1)
		if tc.writeFail {
			write = fail
		}
		db := testdb.Offline(t, pending, row, write)
		job := jobs.JobRule{Registry: &jobs.NotificationRuleRegistry{DB: db.DB}}
		err := sendPending(t.Context(), job, func(_ context.Context, q api.EmailSendRequest) (api.EmailSendResult, error) {
			if q.ToEmail != "user@example.invalid" || q.FromName != "App" || q.Subject != "Subject" {
				t.Fatal(q)
			}
			return tc.result, tc.err
		}, 3, "failure")
		if (err != nil) != tc.writeFail || len(db.Commands) != 3 {
			t.Fatal(err, len(db.Commands))
		}
		update := db.Commands[2].Lookup("updates", "0").Document()
		fields := update.Lookup("u", "$set").Document()
		if update.Lookup("q", "_id").ObjectID() != id || fields.Lookup("status").StringValue() != tc.status || fields.Lookup("errorMessage").StringValue() != tc.msg {
			t.Fatal(update)
		}
		if tc.status == "SENT" && fields.Lookup("providerMessageId").StringValue() != "msg" {
			t.Fatal(fields)
		}
	}
}
