package service

import (
	"context"
	"errors"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"maps"
	"reflect"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	changes "github.com/fssrepository/myscoutee-base/server/go/common/config/mongo"
	"github.com/fssrepository/myscoutee-base/server/go/common/util"
	localization "github.com/fssrepository/myscoutee-base/server/go/domain/localization/service"
	jobs "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/service"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func TestCampaignSchedule(t *testing.T) {
	const key = "EMAIL_PROMOTIONS_PLANNING_DELAY_MS"
	for value, want := range map[string]int{"invalid": 100, "0": 100, "9223372036854775807": 100, "1000": 1000} {
		t.Setenv(key, value)
		if got := campaignDelay(key, 100); got != time.Duration(want)*time.Millisecond {
			t.Fatal(value, got)
		}
	}
	t.Setenv(key, "1000")
	now := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	if next := nextCampaign(nil, now); next == nil || !next.Equal(now.Add(time.Minute)) {
		t.Fatal(next)
	}
	for _, rule := range []bson.M{{"scheduleType": "once"}, {"scheduleType": "cron"}, {"cronExpression": "invalid"}, {"cronExpression": "0 0 9 * * *", "timezone": "Invalid/Zone"}} {
		if next := nextCampaign(rule, now); next != nil {
			t.Fatal(rule, next)
		}
	}
	if campaignDue(nil, now) || campaignDue(bson.M{"enabled": true}, now) {
		t.Fatal("missing rule")
	}
	for _, tc := range []struct {
		fields bson.M
		want   bool
	}{
		{nil, true}, {bson.M{"suspended": true}, false},
		{bson.M{"scheduleType": "one-time", "oneTimeAtIso": util.ISO(now)}, true},
		{bson.M{"scheduleType": "once", "oneTimeAtIso": util.ISO(now), "lastRunAtIso": util.ISO(now)}, false},
		{bson.M{"scheduleType": "once"}, false},
		{bson.M{"scheduleType": "cron", "cronExpression": "0 0 9 * * *"}, false},
		{bson.M{"cronExpression": "0 0 9 * * *", "createdDate": util.ISO(now.Add(-2 * time.Hour))}, true},
		{bson.M{"lastRunAtIso": util.ISO(now)}, false},
		{bson.M{"nextRunAtIso": util.ISO(now)}, true},
	} {
		r := bson.M{"enabled": true, "ruleKey": "offer"}
		maps.Copy(r, tc.fields)
		if campaignDue(r, now) != tc.want {
			t.Fatal(tc)
		}
	}
}

func TestCampaignWatch(t *testing.T) {
	w := MessageWorker{Labels: localization.Consumer(nil)}
	box := jobs.Outbox{}
	t.Setenv("EMAIL_ENABLED", "false")
	w.WatchCampaigns(t.Context(), nil, nil, box)
	t.Setenv("EMAIL_ENABLED", "true")
	t.Setenv("EMAIL_PROMOTIONS_ENABLED", "false")
	w.WatchCampaigns(t.Context(), nil, nil, box)
	t.Setenv("EMAIL_PROMOTIONS_ENABLED", "true")
	synctest.Test(t, func(t *testing.T) {
		db := testdb.Offline(t, testdb.Rows(campaigns), testdb.Rows(campaigns, bson.M{}), testdb.Failure(), testdb.Failure(), ruleRows())
		registry := &jobs.NotificationRuleRegistry{DB: db.DB}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		w.WatchCampaigns(ctx, &changes.Changes{}, registry, box)
		var rev atomic.Uint64
		query := campaignPresence(db.DB, &rev)
		for i := range 3 {
			ok, err := query(ctx)
			if ok != (i == 1) || (err != nil) != (i == 2) || rev.Load() != uint64(i+1) {
				t.Fatal(i, ok, err)
			}
		}
		ticks := 0
		go w.pollCampaigns(ctx, time.Second, func() bool { ticks++; return ticks > 1 }, registry, box, &rev)
		time.Sleep(3500 * time.Millisecond)
		synctest.Wait()
		cancel()
		synctest.Wait()
		if ticks != 3 || len(db.Commands) != 5 {
			t.Fatal(ticks, len(db.Commands))
		}
	})
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		db := testdb.Offline(t)
		w.pollCampaigns(ctx, time.Second, func() bool { cancel(); return true }, &jobs.NotificationRuleRegistry{DB: db.DB}, box, new(atomic.Uint64))
	})
}

func TestPlanCampaigns(t *testing.T) {
	t.Setenv("ADMIN_STATS_ENABLED", "false")
	cfg := timedRule(planningRule)
	rule, saved, fail := ruleRows(cfg), previousTask(cfg), testdb.Failure()
	group := maps.Clone(cfg)
	group["baseGroupId"] = "work"
	groupRule := ruleRows(group)
	for _, tc := range []struct {
		steps  []bson.D
		failed bool
	}{
		{[]bson.D{fail}, true},
		{[]bson.D{rule, fail}, true},
		{[]bson.D{ruleRows(bson.M{"ruleKey": planningRule})}, false},
		{[]bson.D{rule, rule, saved, fail, saved}, true},
		{[]bson.D{groupRule, groupRule, previousTask(group), testdb.Rows(campaigns, bson.M{}, bson.M{"enabled": true, "ruleKey": "send"}), testdb.Written(0), saved}, false},
	} {
		db := testdb.Offline(t, tc.steps...)
		w := MessageWorker{Labels: localization.Consumer(nil)}
		err := w.planCampaigns(t.Context(), &jobs.NotificationRuleRegistry{DB: db.DB}, jobs.Outbox{DB: db.DB}, new(atomic.Uint64))
		if (err != nil) != tc.failed || len(db.Commands) != len(tc.steps) {
			t.Fatal(err, len(db.Commands), len(tc.steps))
		}
	}
}

func TestRunCampaign(t *testing.T) {
	fail, w := testdb.Failure(), testdb.Written(1)
	for _, tc := range []struct {
		kind   string
		steps  []bson.D
		failed bool
	}{
		{"once", []bson.D{fail}, true},
		{"once", []bson.D{w, fail}, true},
		{"once", []bson.D{w, w, fail, w, w}, true},
		{"", []bson.D{w, w, testdb.Rows("emailTemplates"), w, w}, false},
	} {
		db := testdb.Offline(t, tc.steps...)
		rule := bson.M{"ruleKey": "offer", "templateKey": "letter", "scheduleType": tc.kind}
		err := (MessageWorker{}).runCampaign(t.Context(), jobs.JobRule{}, rule, nil, jobs.Outbox{DB: db.DB}, new(atomic.Uint64))
		if (err != nil) != tc.failed || len(db.Commands) != len(tc.steps) {
			t.Fatal(err, len(db.Commands))
		}
		if len(tc.steps) == 5 {
			fields := db.Commands[4].Lookup("updates", "0", "u", "$set").Document()
			if (fields.Lookup("lastRunStatus").StringValue() == "failed") != tc.failed || (fields.Lookup("nextRunAtIso").StringValue() == "") != (tc.kind == "once") {
				t.Fatal(fields)
			}
		}
	}
}

func TestCampaignLimits(t *testing.T) {
	now := time.Now()
	ids := []string{"max", "recent", "old", "new"}
	rows := testdb.Rows("emailOutbox", bson.M{"_id": "max", "sent": 2}, bson.M{"_id": "recent", "last": util.ISO(now)}, bson.M{"_id": "old", "last": util.ISO(now.Add(-2 * time.Hour))}, bson.M{"_id": "new"})
	for _, tc := range []struct{ limit, hours int }{{2, 1}, {0, 1}, {2, 0}, {0, 0}} {
		rule := bson.M{"maxDeliveriesPerUser": tc.limit, "cooldownHours": tc.hours}
		excluded, err := campaignExclusions(t.Context(), testdb.Offline(t, rows).DB, rule, ids, now)
		if err != nil || excluded["max"] != (tc.limit > 0) || excluded["recent"] != (tc.hours > 0) || excluded["old"] || excluded["new"] {
			t.Fatal(err, excluded)
		}
	}
	db := testdb.Offline(t, rows)
	if _, err := campaignExclusions(t.Context(), badMessageRow(db.DB), bson.M{"cooldownHours": 1}, ids, now); err == nil {
		t.Fatal("invalid aggregate")
	}
}

func planningBox(db *mongo.Database) jobs.Outbox {
	return jobs.Outbox{DB: db, Routing: jobs.Routing{Workspaces: func(context.Context, *mongo.Database, []string) (map[string]jobs.Workspace, error) { return nil, nil }}}
}
func audienceError(context.Context, *mongo.Database, string, string) ([]string, error) {
	return nil, errors.New("audience query failed")
}

func TestCampaignAudienceSelection(t *testing.T) {
	for _, scope := range []string{"accepted", "pending", "participants", "invalid"} {
		db := testdb.Offline(t, messageTemplate(), messageBrand(), testdb.Rows("countryPartitions"), testdb.Rows("users"))
		w := MessageWorker{Audience: func(_ context.Context, _ *mongo.Database, event, got string) ([]string, error) {
			if event != "e" || got != scope && !(scope == "invalid" && got == "participants") {
				t.Fatal(event, got)
			}
			if scope == "pending" {
				return nil, nil
			}
			return []string{"u"}, nil
		}}
		rule := bson.M{"eventId": "e", "audienceScope": scope, "templateKey": "letter"}
		switch scope {
		case "accepted":
			rule["minInactiveDays"] = 1
		case "participants":
			rule["maxInactiveDays"] = 2
		case "invalid":
			rule["requireMissingRegisteredDevice"] = true
		}
		got, err := w.planRule(t.Context(), jobs.JobRule{}, rule, nil, planningBox(db.DB), "run", new(atomic.Uint64))
		if err != nil || got.count != 0 {
			t.Fatal(got, err)
		}
		if scope == "pending" {
			if len(db.Commands) != 1 {
				t.Fatal(len(db.Commands))
			}
		} else if cmd := db.Commands[3]; cmd.Lookup("filter", "userId", "$in", "0").StringValue() != "u" || cmd.Lookup("projection", "devices").AsInt64() != 1 {
			t.Fatal(cmd)
		}
	}
	for _, routeFail := range []bool{false, true} {
		db := testdb.Offline(t, messageTemplate())
		box := planningBox(db.DB)
		if routeFail {
			box.Routing.Workspaces = func(context.Context, *mongo.Database, []string) (map[string]jobs.Workspace, error) {
				return nil, errors.New("route failure")
			}
		}
		w := MessageWorker{Audience: audienceError}
		if _, err := w.planRule(t.Context(), jobs.JobRule{}, bson.M{"eventId": "e", "templateKey": "letter"}, nil, box, "run", new(atomic.Uint64)); err == nil {
			t.Fatal("missing failure")
		}
	}
}

func TestCampaignFallback(t *testing.T) {
	rule := bson.M{"templateKey": "letter", "notificationTemplateKey": "push", "ruleKey": "offer", "maxDeliveriesPerUser": 1}
	noPush := testdb.Rows("notificationTemplates")
	countries := testdb.Rows("countryPartitions", bson.M{"countryCode": "HU", "countryName": "Hungary"})
	users := testdb.Rows("users", bson.M{}, bson.M{"userId": "inactive", "status": "I"}, bson.M{"userId": "none"}, bson.M{"userId": "u", "email": "a@example.invalid", "partitionKey": "country:hu"}, bson.M{"userId": "sent", "email": "b@example.invalid"})
	active := testdb.Rows(campaigns, bson.M{"_id": "offer"})
	excluded := testdb.Rows("emailOutbox", bson.M{"_id": "sent", "sent": 1})
	w := testdb.Written(1)
	steps := []bson.D{noPush, messageTemplate(), messageBrand(), countries, users, active, excluded, w, w}
	for i := -1; i < len(steps); i++ {
		replies := append([]bson.D{}, steps...)
		if i >= 0 {
			replies[i] = testdb.Failure()
		}
		db := testdb.Offline(t, replies...)
		got, err := (MessageWorker{}).planRule(t.Context(), jobs.JobRule{}, rule, nil, planningBox(db.DB), "run", new(atomic.Uint64))
		if i >= 0 {
			if err == nil || len(db.Commands) != i+1 {
				t.Fatal(i, err, len(db.Commands))
			}
		} else {
			if err != nil || got.emails != 1 || got.count != 1 || got.failed != 1 || len(db.Commands) != len(steps) {
				t.Fatal(got, err, len(db.Commands))
			}
			if cmd := db.Commands[8]; cmd.Lookup("documents", "0", "templateVariables", "countryName").StringValue() != "Hungary" || !cmd.Lookup("documents", "1").IsZero() {
				t.Fatal(cmd)
			}
		}
	}
	for _, tc := range []struct {
		template, rule bson.M
		want           int
	}{
		{bson.M{}, bson.M{"templateKey": "bad"}, 3},
		{bson.M{"titleTemplate": "missing body"}, bson.M{"notificationTemplateKey": "bad"}, 3},
	} {
		db := testdb.Offline(t, testdb.Rows("templates", tc.template), messageBrand(), countries, users, active, w)
		got, err := (MessageWorker{}).planRule(t.Context(), jobs.JobRule{}, tc.rule, nil, planningBox(db.DB), "run", new(atomic.Uint64))
		if err != nil || got.failed != tc.want || got.count != 0 {
			t.Fatal(got, err)
		}
	}
	db := testdb.Offline(t, messageTemplate(), messageBrand(), countries, testdb.Rows("users", bson.M{}), active)
	got, err := (MessageWorker{}).planRule(t.Context(), jobs.JobRule{}, bson.M{"templateKey": "letter"}, nil, planningBox(db.DB), "run", new(atomic.Uint64))
	if err != nil || got.count != 0 || len(db.Commands) != 5 {
		t.Fatal(got, err, len(db.Commands))
	}
}

func TestCampaignRechecksBeforeDelivery(t *testing.T) {
	rule := bson.M{"notificationTemplateKey": "push"}
	active, stopped := testdb.Rows(campaigns, bson.M{"_id": "rule"}), testdb.Rows(campaigns)
	fail, w := testdb.Failure(), testdb.Written(1)
	users := testdb.Rows("users", bson.M{"userId": "u"})
	prefix := []bson.D{pushTemplate(), messageBrand(), testdb.Rows("countryPartitions"), users}
	for _, tc := range []struct {
		name     string
		changeAt int
		steps    []bson.D
		status   string
		failed   bool
	}{
		{"stopped", 0, []bson.D{stopped}, "suspended", false},
		{"error on send", 0, []bson.D{active, fail}, "completed", true},
		{"before send", 5, []bson.D{active, stopped}, "suspended", false},
		{"before send error", 5, []bson.D{active, fail}, "completed", true},
		{"resumed", 5, append(append([]bson.D{active, active}, pushReplies()...), w), "completed", false},
		{"after send", 6, append(append([]bson.D{active}, pushReplies()...), stopped, w), "suspended", false},
		{"after send error", 6, append(append([]bson.D{active}, pushReplies()...), fail), "completed", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t)
			rev := new(atomic.Uint64)
			steps := append(prefix, tc.steps...)
			db.Respond = func(name string, body bson.M) bson.D {
				i := len(db.Commands)
				if i == tc.changeAt {
					rev.Add(1)
				}
				if i > len(steps) {
					t.Fatal(name, body)
				}
				return steps[i-1]
			}
			got, err := (MessageWorker{}).planRule(t.Context(), jobs.JobRule{}, rule, nil, planningBox(db.DB), "run", rev)
			if (err != nil) != tc.failed || got.status != tc.status || len(db.Commands) != len(steps) {
				t.Fatal(got, err, len(db.Commands))
			}
			if tc.name == "resumed" && got.notifications != 1 {
				t.Fatal(got)
			}
		})
	}
}

func TestCampaignRechecksEachBatch(t *testing.T) {
	first := bson.D{{Key: "ok", Value: 1}, {Key: "cursor", Value: bson.M{"id": int64(12), "ns": "test.users", "firstBatch": bson.A{bson.M{}, bson.M{"userId": "inactive", "status": "I"}}}}}
	next := bson.D{{Key: "ok", Value: 1}, {Key: "cursor", Value: bson.M{"id": int64(0), "ns": "test.users", "nextBatch": bson.A{bson.M{"userId": "u", "email": "a@example.invalid"}}}}}
	db := testdb.Offline(t, messageTemplate(), messageBrand(), testdb.Rows("countryPartitions"), first, testdb.Rows(campaigns, bson.M{"_id": "offer"}), next, testdb.Rows(campaigns))
	rule := bson.M{"ruleKey": "offer", "templateKey": "letter"}
	got, err := (MessageWorker{}).planRule(t.Context(), jobs.JobRule{}, rule, nil, planningBox(db.DB), "run", new(atomic.Uint64))
	if err != nil || got.status != "suspended" || len(db.Commands) != 7 || db.Commands[5].Lookup("getMore").Int64() != 12 || db.Commands[6].Lookup("find").StringValue() != campaigns {
		t.Fatal(got, err, len(db.Commands))
	}
}

func TestInvalidCampaignRecipient(t *testing.T) {
	fixture := testdb.Offline(t, messageTemplate(), messageBrand(), testdb.Rows("countryPartitions"), testdb.Rows("users", bson.M{"invalid": true}), testdb.Rows(campaigns, bson.M{}))
	registry := bson.NewRegistry()
	kind := reflect.TypeFor[bson.M]()
	original, err := registry.LookupDecoder(kind)
	if err != nil {
		t.Fatal(err)
	}
	bad := errors.New("invalid recipient")
	registry.RegisterTypeDecoder(kind, bson.ValueDecoderFunc(func(ctx bson.DecodeContext, r bson.ValueReader, v reflect.Value) error {
		if err := original.DecodeValue(ctx, r, v); err != nil {
			return err
		}
		if v.Interface().(bson.M)["invalid"] == true {
			return bad
		}
		return nil
	}))
	db := fixture.DB.Client().Database("test", options.Database().SetRegistry(registry))
	_, err = (MessageWorker{}).planRule(t.Context(), jobs.JobRule{}, bson.M{"templateKey": "letter"}, nil, planningBox(db), "run", new(atomic.Uint64))
	if !errors.Is(err, bad) || len(fixture.Commands) != 5 {
		t.Fatal(err, len(fixture.Commands))
	}
}
