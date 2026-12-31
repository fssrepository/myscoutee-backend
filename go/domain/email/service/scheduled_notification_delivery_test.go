package service

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	jobs "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/service"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func TestEventVariables(t *testing.T) {
	for _, tc := range []struct{ reason, kind, tone string }{
		{"deleted,modified", "event-deleted", "danger"},
		{"under-review", "event-under-review", "warning"},
		{"modified", "event-modified", "success"},
		{"unpublished", "event-details-changed", "info"},
		{"schedule", "event-details-changed", "info"},
		{"sub-events", "event-details-changed", "info"},
		{"other", "event-details-changed", "info"},
	} {
		got := eventVariables(bson.M{"eventId": "e"}, bson.M{"changeReasons": tc.reason}, nil, false, "https://site")
		if got["notification_kind"] != tc.kind || got["notification_tone"] != tc.tone || got["cta_url"] != "https://site/game" {
			t.Fatal(tc, got)
		}
	}
	if vars := eventVariables(nil, bson.M{"stageName": "Round"}, nil, true, ""); vars["stage_name"] != "Round" {
		t.Fatal(vars)
	}
}

func TestMessageTemplates(t *testing.T) {
	if tmpl, err := enabledTemplate(t.Context(), nil, nil, "users", ""); tmpl != nil || err != nil {
		t.Fatal(tmpl, err)
	}
	for _, tc := range []struct {
		template bson.M
		ok       bool
	}{
		{nil, false}, {bson.M{"subjectTemplate": "subject"}, false},
		{bson.M{"subjectTemplate": "subject", "htmlTemplate": "html"}, true},
		{bson.M{"subjectTemplate": "subject", "textTemplate": "text"}, true},
	} {
		item := templateEmail(nil, bson.M{"email": "me@example.invalid"}, tc.template, nil, "now", "event", "actor")
		if (item != nil) != tc.ok || tc.ok && item["status"] != "PENDING" {
			t.Fatal(item)
		}
	}
	user := bson.M{"userId": "u"}
	for _, tc := range []struct{ user, template bson.M }{{user, nil}, {nil, bson.M{}}, {user, bson.M{}}, {user, bson.M{"titleTemplate": "title"}}} {
		if ok, err := sendScheduledNotification(t.Context(), jobs.Outbox{}, tc.user, tc.template, nil, "key", "base"); ok || err != nil {
			t.Fatal(ok, err)
		}
	}
	for _, url := range []string{"http://example", "https://example"} {
		db := testdb.Offline(t, testdb.Failure())
		if ok, err := sendScheduledNotification(t.Context(), jobs.Outbox{DB: db.DB}, user, bson.M{"titleTemplate": "title", "bodyTemplate": "body", "ctaPath": url}, nil, "rule", ""); ok || err == nil {
			t.Fatal(ok, err)
		}
	}
}

func messageBrand() bson.D {
	return testdb.Rows("deploymentConfigurations", bson.M{"branding": bson.M{"productName": "Site", "logoUrl": "/logo", "revision": 2}})
}
func messageTemplate() bson.D {
	return testdb.Rows("emailTemplates", bson.M{"subjectTemplate": "subject", "textTemplate": "message"})
}
func pushTemplate() bson.D {
	return testdb.Rows("notificationTemplates", bson.M{"templateKey": "push", "titleTemplate": "Title", "bodyTemplate": "Message"})
}
func pushReplies() []bson.D {
	return []bson.D{testdb.Rows("users", bson.M{"userId": "u"}), testdb.Rows("notificationOutbox"), previousTask(bson.M{"_id": "receipt"}), testdb.Rows("notificationOutbox", bson.M{"n": 1}), testdb.Written(1)}
}
func badMessageRow(db *mongo.Database) *mongo.Database {
	registry := bson.NewRegistry()
	registry.RegisterTypeDecoder(reflect.TypeFor[bson.M](), bson.ValueDecoderFunc(func(bson.DecodeContext, bson.ValueReader, reflect.Value) error { return errors.New("invalid row") }))
	return db.Client().Database("test", options.Database().SetRegistry(registry))
}

func TestEventAudience(t *testing.T) {
	for _, tc := range []struct {
		action, id, scope, status string
		fail                      bool
	}{
		{"event.stage.reminder", "", "", "skipped", false},
		{"event.definition.changed", "", "", "completed", false},
		{"event.definition.changed", "e", "all", "completed", false},
		{"event.stage.reminder", "e", "accepted", "completed", false},
		{"event.stage.reminder", "e", "accepted", "completed", true},
	} {
		called := ""
		worker := MessageWorker{Audience: func(_ context.Context, _ *mongo.Database, id, scope string) ([]string, error) {
			called = scope
			if tc.fail {
				return nil, errors.New("query")
			}
			return nil, nil
		}}
		result, err := worker.execute(t.Context(), bson.M{"actionKey": tc.action, "eventId": tc.id}, jobs.Outbox{}, nil, "run")
		if (err != nil) != tc.fail || result.status != tc.status || called != tc.scope {
			t.Fatal(tc, result, err, called)
		}
	}
}

func TestEventDelivery(t *testing.T) {
	t.Setenv("EMAIL_ENABLED", "true")
	task := bson.M{"actionKey": "event.definition.changed", "eventId": "e", "notificationTemplateKey": "push", "emailTemplateKey": "email"}
	payload := bson.M{"audienceUserIds": "u,u"}
	labels := messageLabels{"admin.jobs.run.detail.message.change.summary": "{sent}/{queued}/{skipped}"}
	recipient := bson.M{"userId": "u", "name": "Ada Example", "email": "a@example.invalid"}
	users := testdb.Rows("users", recipient)
	w, fail := testdb.Written(1), testdb.Failure()
	noPush, noEmail := testdb.Rows("notificationTemplates"), testdb.Rows("emailTemplates")
	steps := []bson.D{noPush, messageTemplate(), messageBrand(), users, w, w}
	for i := range steps {
		replies := slices.Clone(steps)
		replies[i] = fail
		db := testdb.Offline(t, replies...)
		if _, err := (MessageWorker{}).deliverEvent(t.Context(), task, payload, jobs.Outbox{DB: db.DB}, nil, "r"); err == nil || len(db.Commands) != i+1 {
			t.Fatal(i, err, len(db.Commands))
		}
	}
	partial := bson.D{{Key: "ok", Value: 1}, {Key: "cursor", Value: bson.M{"id": int64(8), "ns": "test.users", "firstBatch": bson.A{}}}}
	for _, tc := range [][]bson.D{{noPush, noEmail, messageBrand(), partial, fail}, {pushTemplate(), noEmail, messageBrand(), users, fail}} {
		db := testdb.Offline(t, tc...)
		if _, err := (MessageWorker{}).deliverEvent(t.Context(), task, payload, jobs.Outbox{DB: db.DB}, nil, "r"); err == nil {
			t.Fatal(db.Commands)
		}
	}
	db := testdb.Offline(t, messageBrand(), users)
	if _, err := (MessageWorker{}).deliverEvent(t.Context(), nil, payload, jobs.Outbox{DB: badMessageRow(db.DB)}, nil, "r"); err == nil || len(db.Commands) != 2 {
		t.Fatal(err, len(db.Commands))
	}
	for _, tc := range []struct {
		name     string
		steps    []bson.D
		firebase bool
		summary  string
		count    int
	}{
		{"email", steps, false, "0/1/0", 1},
		{"empty", []bson.D{noPush, noEmail, messageBrand(), testdb.Rows("users")}, false, "0/0/0", 0},
		{"skipped", []bson.D{noPush, messageTemplate(), messageBrand(), testdb.Rows("users", bson.M{"userId": "u"}), w}, false, "0/0/1", 0},
		{"bad template", []bson.D{noPush, testdb.Rows("emailTemplates", bson.M{}), messageBrand(), users, w}, false, "0/0/1", 0},
		{"push", append(append([]bson.D{pushTemplate(), messageTemplate(), messageBrand(), users}, pushReplies()...), w), true, "1/0/0", 1},
		{"both", append(append([]bson.D{pushTemplate(), messageTemplate(), messageBrand(), users}, pushReplies()...), w, w), false, "1/1/0", 1},
		{"no email", append(append([]bson.D{pushTemplate(), noEmail, messageBrand(), users}, pushReplies()...), w), false, "1/0/0", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			got, err := (MessageWorker{}).deliverEvent(t.Context(), task, payload, jobs.Outbox{DB: db.DB, Firebase: tc.firebase}, labels, "r")
			if err != nil || got.detail != tc.summary || got.count != tc.count || len(db.Commands) != len(tc.steps) {
				t.Fatal(err, got, len(db.Commands))
			}
			if tc.name == "email" && db.Commands[5].Lookup("documents", "0", "templateVariables", "user_first_name").StringValue() != "Ada" {
				t.Fatal(db.Commands[5])
			}
		})
	}
	t.Setenv("EMAIL_ENABLED", "false")
	worker := MessageWorker{Audience: func(context.Context, *mongo.Database, string, string) ([]string, error) { return []string{"u"}, nil }}
	db = testdb.Offline(t, messageBrand(), users, w)
	got, err := worker.deliverEvent(t.Context(), bson.M{"actionKey": "event.stage.reminder", "eventId": "e"}, nil, jobs.Outbox{DB: db.DB}, messageLabels{"admin.jobs.run.detail.message.stage.summary": "stage"}, "r")
	if err != nil || got.detail != "stage" || got.failed != 1 {
		t.Fatal(got, err)
	}
}
