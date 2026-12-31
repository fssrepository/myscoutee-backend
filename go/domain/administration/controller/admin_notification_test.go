package controller

import (
	"context"
	"testing"
	"testing/synctest"

	events "github.com/fssrepository/myscoutee-backend/go/domain/events/service"
	notify "github.com/fssrepository/myscoutee-backend/go/domain/notifications/service"
	payments "github.com/fssrepository/myscoutee-backend/go/domain/payments/service"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	account "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
	chat "github.com/fssrepository/myscoutee-base/server/go/domain/chat/controller"
	localization "github.com/fssrepository/myscoutee-base/server/go/domain/localization/service"
	media "github.com/fssrepository/myscoutee-base/server/go/domain/media/service"
	jobs "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/service"
	platform "github.com/fssrepository/myscoutee-base/server/go/domain/platform/config"
	settings "github.com/fssrepository/myscoutee-base/server/go/domain/platform/service"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func TestNotifyParams(t *testing.T) {
	for _, fail := range []bool{false, true} {
		db := testdb.Offline(t, testdb.Rows("appSettings", bson.M{"adminEmails": bson.A{"me"}}))
		if fail {
			db.Respond = func(_ string, _ bson.M) bson.D { return testdb.Failure() }
		} else {
			db.Respond = func(_ string, _ bson.M) bson.D { return testdb.Rows("users", bson.M{"userId": "me"}) }
		}
		a := account.Accounts{Config: &platform.Runtime{}, Settings: settings.NewSettings(t.Context(), db.DB, nil)}
		a.DB = db.DB
		if err := notifyParams(t.Context(), a, nil, "config", "me", "jobs", "update", 2); (err != nil) != fail || len(db.Commands) != 2 {
			t.Fatal(err, len(db.Commands))
		}
	}
}

func manualRule(key string) bson.M {
	return bson.M{"ruleKey": key, "enabled": true, "manualRunEnabled": true, "label": " Manual "}
}
func TestManualNotificationAdmission(t *testing.T) {
	t.Setenv("ADMIN_STATS_ENABLED", "false")
	const coll = "notificationRuleConfigs"
	fail := testdb.Failure()
	rule := manualRule("unknown")
	active := testdb.Rows(coll, rule)
	saved := adminValue(rule)
	finished := adminValue(bson.M{"runState": bson.M{"lastRunAtIso": "finished"}})
	for _, tc := range []struct {
		steps  []bson.D
		reason string
	}{
		{[]bson.D{fail}, ""},
		{[]bson.D{testdb.Rows(coll)}, "rule.not.found"},
		{[]bson.D{testdb.Rows(coll, bson.M{})}, "manual.disabled"},
		{[]bson.D{testdb.Rows(coll, bson.M{"manualRunEnabled": false})}, "manual.disabled"},
		{[]bson.D{testdb.Rows(coll, bson.M{"manualRunEnabled": true})}, "manual.suspended"},
		{[]bson.D{testdb.Rows(coll, bson.M{"manualRunEnabled": true, "enabled": false})}, "manual.suspended"},
		{[]bson.D{active, fail}, ""},
		{[]bson.D{active, adminValue(nil)}, "manual.busy"},
		{[]bson.D{active, saved, fail}, ""},
		{[]bson.D{active, saved, saved}, "action.no.manual.worker"},
		{[]bson.D{active, saved, finished}, "action.no.manual.worker"},
	} {
		db := testdb.Offline(t, tc.steps...)
		center := notify.AdminNotifications{Registry: &jobs.NotificationRuleRegistry{DB: db.DB}}
		got, err := runNotification(t.Context(), t.Context(), center, "owner", "unknown", jobs.Outbox{}, nil, chat.ChatState{}, localization.Consumer(nil))
		if (err != nil) != (tc.reason == "") || len(db.Commands) != len(tc.steps) || err == nil && (got["status"] != "skipped" || got["detail"] != "admin.jobs.run.detail."+tc.reason) {
			t.Fatal(tc.reason, got, err, len(db.Commands))
		}
		if len(tc.steps) == 3 && err == nil && tc.steps[2][1].Value.(bson.M)["runState"] != nil && got["ranAtIso"] != "finished" {
			t.Fatal(got)
		}
	}
}

func TestManualNotificationWorkers(t *testing.T) {
	t.Setenv("ADMIN_STATS_ENABLED", "false")
	fail, w := testdb.Failure(), testdb.Written(1)
	saved := adminValue(bson.M{"enabled": true})
	for _, tc := range []struct {
		name, key string
		steps     []bson.D
		cancel    bool
		finish    string
	}{
		{"media", media.DeletionJob, []bson.D{testdb.Rows("notificationRuleConfigs")}, false, ""},
		{"exchange unavailable", payments.RateRule, []bson.D{fail, saved}, false, "failed"},
		{"claim failed", events.RandomRule, []bson.D{fail, w, saved}, false, "failed"},
		{"progress failed", events.MetRule, []bson.D{saved, fail, w, saved}, false, "failed"},
		{"no players", events.RandomRule, []bson.D{saved, saved, bson.D{{Key: "ok", Value: 1}, {Key: "values", Value: bson.A{}}}, testdb.Rows("users"), saved}, false, "completed"},
		{"cancelled", payments.RateRule, []bson.D{fail, saved}, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rule := manualRule(tc.key)
				steps := append([]bson.D{testdb.Rows("notificationRuleConfigs", rule), adminValue(rule)}, tc.steps...)
				db := testdb.Offline(t, steps...)
				registry := &jobs.NotificationRuleRegistry{DB: db.DB}
				center := notify.AdminNotifications{Registry: registry, Group: new("workspace")}
				if tc.key == events.RandomRule || tc.key == events.MetRule {
					center.Group = nil
				}
				box := jobs.Outbox{DB: db.DB, Routing: jobs.Routing{Workspaces: func(context.Context, *mongo.Database, []string) (map[string]jobs.Workspace, error) { return nil, nil }}}
				parent, cancel := context.WithCancel(t.Context())
				defer cancel()
				if tc.cancel {
					cancel()
				}
				got, err := runNotification(t.Context(), parent, center, "owner", tc.key, box, []media.MediaDeletionWorker{{}, {Registry: registry}}, chat.ChatState{}, localization.Consumer(nil))
				synctest.Wait()
				if err != nil || got["status"] != "running" || got["label"] != "Manual" || len(db.Commands) != len(steps) {
					t.Fatal(got, err, len(db.Commands), len(steps))
				}
				if tc.finish != "" {
					last := db.Commands[len(db.Commands)-1]
					if last.Lookup("update", "$set", "runState.lastRunStatus").StringValue() != tc.finish {
						t.Fatal(last)
					}
				}
			})
		})
	}
}
