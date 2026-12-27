package service

import (
	"context"
	"errors"
	"testing"
	"time"

	changes "github.com/fssrepository/myscoutee-base/server/go/common/config/mongo"
	"github.com/fssrepository/myscoutee-base/server/go/common/util"
	"github.com/fssrepository/myscoutee-base/server/go/domain/integrations/controller"
	"github.com/fssrepository/myscoutee-base/server/go/domain/integrations/document"
	integration "github.com/fssrepository/myscoutee-base/server/go/domain/integrations/service"
	jobs "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/service"
	"github.com/fssrepository/myscoutee-backend/go/common/delivery"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func TestServerWebhookRetryRegistration(t *testing.T) {
	t.Setenv("OUTBOUND_RETRY_INITIAL_DELAY_MS", "60000")
	t.Setenv("OUTBOUND_RETRY_MAX_WORKERS", "1")
	ctx := t.Context()
	worker, err := delivery.NewWorker(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ok := bson.D{{Key: "ok", Value: 1}, {Key: "n", Value: 1}}
	fail := bson.D{{Key: "ok", Value: 0}, {Key: "errmsg", Value: "storage unavailable"}}
	for _, tc := range []struct {
		name                     string
		group                    *string
		replies                  []bson.D
		failRegister, failRetain bool
	}{
		{"index unavailable", nil, []bson.D{fail}, true, false},
		{"retention failed", nil, []bson.D{ok, fail}, false, true},
		{"personal", nil, []bson.D{ok, ok, ok}, false, false},
		{"group", new("club"), []bson.D{ok, ok, ok}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.replies...)
			w := &controller.WebhookWorker{Registry: &jobs.NotificationRuleRegistry{DB: db.DB}}
			err := RegisterWebhookRetries(worker, &changes.Changes{}, w)
			if (err != nil) != tc.failRegister || (w.Retain == nil) != tc.failRegister {
				t.Fatal("unexpected registration", err)
			}
			if db.Commands[0].Lookup("createIndexes").StringValue() != "integrationWebhookRetries" {
				t.Fatal("wrong collection")
			}
			if tc.failRegister {
				return
			}
			start := time.Now()
			err = w.Retain(ctx, "delivery", tc.group, 1)
			if (err != nil) != tc.failRetain || len(db.Commands) != len(tc.replies) {
				t.Fatal(err, len(db.Commands))
			}
			update := db.Commands[1].Lookup("updates", "0").Document()
			task := update.Lookup("u", "$setOnInsert").Document()
			if update.Lookup("q", "_id").StringValue() != "delivery" || task.Lookup("request", "deliveryId").StringValue() != "delivery" || task.Lookup("operation").StringValue() != "webhook-delivery" || task.Lookup("jobs", "0", "ruleKey").StringValue() != controller.WebhookJob || task.Lookup("attemptCount").AsInt64() != 1 {
				t.Fatal("lost original delivery binding", task)
			}
			deadline := task.Lookup("nextAttemptAt").DateTime()
			if deadline < start.Add(time.Minute).UnixMilli() || deadline > time.Now().Add(time.Minute).UnixMilli() {
				t.Fatal("unexpected first retry", deadline)
			}
			key := task.Lookup("request", "baseGroupId").StringValue()
			group := task.Lookup("jobs", "0", "groupId")
			if tc.group == nil {
				if key != "" || group.Type != bson.TypeNull {
					t.Fatal("wrong personal retry group")
				}
			} else if key != *tc.group || group.StringValue() != *tc.group {
				t.Fatal("wrong group")
			}
		})
	}
}

func TestWebhookRetryUsesCurrentDeliveryAndExistingBudget(t *testing.T) {
	rows := func(status string) bson.D {
		return testdb.Rows(document.IntegrationWebhookDeliveryCollection, bson.M{"_id": "delivery", "status": status, "attemptCount": 1})
	}
	missing := testdb.Rows(document.IntegrationWebhookDeliveryCollection)
	unavailable := bson.D{{Key: "ok", Value: 0}, {Key: "errmsg", Value: "storage unavailable"}}
	written := bson.D{{Key: "ok", Value: 1}, {Key: "n", Value: 1}}
	for _, tc := range []struct {
		name            string
		replies         []bson.D
		attempt, status int
		providerErr     error
		sent            bool
		want            string
	}{
		{"removed", []bson.D{missing}, 2, 0, nil, false, "done"},
		{"read failed", []bson.D{unavailable}, 2, 0, nil, false, "error"},
		{"already delivered", []bson.D{rows("SENT")}, 2, 0, nil, false, "done"},
		{"already terminal", []bson.D{rows("FAILED")}, 2, 0, nil, false, "permanent"},
		{"success", []bson.D{rows("RETRY"), written}, 2, 204, nil, true, "done"},
		{"save failed", []bson.D{rows("RETRY"), unavailable}, 2, 204, nil, true, "error"},
		{"transient", []bson.D{rows("RETRY"), written}, 2, 503, nil, true, "error"},
		{"budget exhausted", []bson.D{rows("RETRY"), written}, 3, 503, nil, true, "permanent"},
		{"local throttle", []bson.D{rows("RETRY"), written}, 3, 0, integration.ErrThrottled, true, "deferred"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := testdb.Offline(t, tc.replies...)
			w := &controller.WebhookWorker{Registry: &jobs.NotificationRuleRegistry{DB: f.DB}}
			calls := 0
			w.Webhook = &controller.Watch{Send: func(_ context.Context, db *mongo.Database, d *document.IntegrationWebhookDelivery) (int, error) {
				if db != f.DB || d.ID != "delivery" || int(*d.AttemptCount) != tc.attempt-1 {
					t.Fatal("lost original delivery or budget")
				}
				calls++
				return tc.status, tc.providerErr
			}}
			send, _ := webhookDeliveryHandlers(w)
			err := send(t.Context(), &delivery.OutboundRetryTask{Request: bson.M{"deliveryId": "delivery"}, AttemptCount: tc.attempt})
			if len(f.Commands) != len(tc.replies) || f.Commands[0].Lookup("filter", "_id").StringValue() != "delivery" || (calls == 1) != tc.sent || calls > 1 {
				t.Fatal(calls, len(f.Commands))
			}
			outcome := "error"
			switch {
			case err == nil:
				outcome = "done"
			case errors.Is(err, delivery.PermanentFailure):
				outcome = "permanent"
			case errors.Is(err, delivery.Deferred(time.Second)):
				outcome = "deferred"
			}
			if outcome != tc.want {
				t.Fatal(outcome, err)
			}
			if tc.sent {
				expected := tc.attempt
				if tc.want == "deferred" {
					expected--
				}
				if saved := f.Commands[1].Lookup("updates", "0", "u", "$set", "attemptCount").AsInt64(); saved != int64(expected) {
					t.Fatal("incorrect saved attempts", saved)
				}
			}
		})
	}
}

func TestWebhookReportCannotOverwriteALaterAttempt(t *testing.T) {
	later := time.Now().Add(time.Minute)
	for _, tc := range []struct {
		status, saved string
		deadline      *time.Time
	}{
		{"completed", "SENT", nil}, {"failed", "FAILED", nil}, {"retry", "RETRY", &later},
	} {
		t.Run(tc.status, func(t *testing.T) {
			f := testdb.Offline(t, bson.D{{Key: "ok", Value: 1}, {Key: "n", Value: 0}})
			_, outcome := webhookDeliveryHandlers(&controller.WebhookWorker{Registry: &jobs.NotificationRuleRegistry{DB: f.DB}})
			err := outcome(t.Context(), &delivery.OutboundRetryTask{Request: bson.M{"deliveryId": "delivery"}, AttemptCount: 2, Status: tc.status, NextAttemptAt: tc.deadline})
			if err != nil {
				t.Fatal(err)
			}
			update := f.Commands[0].Lookup("updates", "0").Document()
			set := update.Lookup("u", "$set").Document()
			if update.Lookup("q", "_id").StringValue() != "delivery" || update.Lookup("q", "attemptCount", "$lte").AsInt64() != 2 || set.Lookup("status").StringValue() != tc.saved || set.Lookup("attemptCount").AsInt64() != 2 {
				t.Fatal(update)
			}
			if tc.deadline == nil {
				if update.Lookup("u", "$unset", "nextAttemptAtIso").Type == 0 {
					t.Fatal("terminal report kept retry")
				}
			} else if set.Lookup("nextAttemptAtIso").StringValue() != util.ISO(later) {
				t.Fatal("wrong deadline")
			}
		})
	}
}
