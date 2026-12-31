package service

import (
	"context"
	"errors"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	changes "github.com/fssrepository/myscoutee-base/server/go/common/config/mongo"
	localization "github.com/fssrepository/myscoutee-base/server/go/domain/localization/service"
	jobs "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/service"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"reflect"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

type affinityStream struct{ changes.Subscription }

func (s *affinityStream) Watch(sub changes.Subscription) { s.Subscription = sub }
func affinityLabels(fail bool) *localization.Cache {
	return localization.Consumer(func(context.Context, string, string, string) (localization.Bundle, error) {
		if fail {
			return localization.Bundle{}, errors.New("labels")
		}
		return localization.Bundle{Lang: "en", Version: "v", Data: map[string]string{}}, nil
	})
}

func TestRecomputeStartup(t *testing.T) {
	var w RecomputeWorker
	t.Setenv("AFFINITY_RECOMPUTE_ENABLED", "false")
	w.Start(t.Context(), nil, nil, nil)
	t.Setenv("AFFINITY_RECOMPUTE_ENABLED", "true")
	t.Setenv("AFFINITY_RECOMPUTE_CHANGE_STREAM_ENABLED", "true")
	t.Setenv("AFFINITY_RECOMPUTE_CHANGE_STREAM_FALLBACK_POLL_ENABLED", "false")
	for _, failed := range []bool{false, true} {
		stream := &affinityStream{}
		reg := &jobs.NotificationRuleRegistry{DB: testdb.Offline(t, rateRows()).DB}
		w.Start(t.Context(), stream, reg, affinityLabels(failed))
		if stream.Name != recomputeRule {
			t.Fatal(stream)
		}
		stream.BeforeWakeup()
		if next, err := stream.Run(t.Context()); (err != nil) != failed || !next.IsZero() {
			t.Fatal(next, err)
		}
	}
	for _, watch := range []string{"false", "true"} {
		t.Setenv("AFFINITY_RECOMPUTE_CHANGE_STREAM_ENABLED", watch)
		t.Setenv("AFFINITY_RECOMPUTE_CHANGE_STREAM_FALLBACK_POLL_ENABLED", "true")
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			db := testdb.Offline(t, rateRows(), rateRows(bson.M{"_id": "t"}), rateRows())
			w.Start(ctx, &affinityStream{}, &jobs.NotificationRuleRegistry{DB: db.DB}, affinityLabels(watch == "true"))
			time.Sleep(2100 * time.Millisecond)
			synctest.Wait()
			cancel()
			synctest.Wait()
			want := 3
			if watch == "true" {
				want = 2
			}
			if len(db.Commands) != want {
				t.Fatal(len(db.Commands))
			}
		})
	}
}

func affinityRuleRow(key string) bson.M {
	return bson.M{"ruleKey": key, "enabled": true, "triggerKind": "timed", "timing": bson.M{"mode": "interval", "time": "00:00", "timezone": "UTC", "intervalAmount": 1, "intervalUnit": "minutes"}}
}
func savedRule(rule bson.M) bson.D { return bson.D{{Key: "ok", Value: 1}, {Key: "value", Value: rule}} }
func TestRecomputeGroupRun(t *testing.T) {
	t.Setenv("ADMIN_STATS_ENABLED", "false")
	none, fail := rateRows(), testdb.Failure()
	cfg := affinityRuleRow(recomputeRule)
	rule, saved := rateRows(cfg), savedRule(cfg)
	past := rateRows(bson.M{"availableAtIso": metAt})
	future := func(year string) bson.D { return rateRows(bson.M{"availableAtIso": year + "-01-01T00:00:00Z"}) }
	groups := rateRows(cfg, bson.M{"ruleKey": recomputeRule, "baseGroupId": "b"}, bson.M{"ruleKey": recomputeRule, "baseGroupId": "c"})
	for _, tc := range []struct {
		name                   string
		steps                  []bson.D
		scheduled, fail, retry bool
	}{
		{"rules", []bson.D{fail}, false, true, false},
		{"disabled", []bson.D{rateRows(bson.M{"ruleKey": recomputeRule})}, true, false, false},
		{"scheduled error", []bson.D{rule, fail}, true, true, false},
		{"wake error", []bson.D{rule, fail}, false, true, false},
		{"empty", []bson.D{rule, none}, false, false, false},
		{"earliest", []bson.D{groups, future("2098"), future("2097"), future("2099")}, false, false, true},
		{"begin", []bson.D{rule, past, fail}, false, true, true},
		{"skip", []bson.D{rule, past, none}, false, false, true},
		{"process", []bson.D{rule, past, rule, saved, fail, saved}, true, true, false},
		{"finished", []bson.D{rule, past, rule, saved, none, none, saved}, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			var worker RecomputeWorker
			worker.Outbox.DB = db.DB
			next, err := worker.run(t.Context(), &jobs.NotificationRuleRegistry{DB: db.DB}, tc.scheduled, true)
			if (err != nil) != tc.fail || next.IsZero() == tc.retry || len(db.Commands) != len(tc.steps) || tc.name == "earliest" && next.Year() != 2097 {
				t.Fatal(next, err, len(db.Commands))
			}
		})
	}
	var worker RecomputeWorker
	reg := &jobs.NotificationRuleRegistry{DB: testdb.Offline(t, fail).DB}
	if _, err := worker.runGroup(t.Context(), jobs.JobRule{Registry: reg, Key: recomputeRule}, true, false); err == nil {
		t.Fatal("failed due check")
	}
	decoder := bson.NewRegistry()
	want := errors.New("malformed task")
	decoder.RegisterTypeDecoder(reflect.TypeFor[bson.M](), bson.ValueDecoderFunc(func(bson.DecodeContext, bson.ValueReader, reflect.Value) error { return want }))
	db := testdb.Offline(t, past).DB.Client().Database("test", options.Database().SetRegistry(decoder))
	if _, err := nextTask(t.Context(), db.Collection(taskCollection), nil); !errors.Is(err, want) {
		t.Fatal(err)
	}
}

func TestRecomputeLease(t *testing.T) {
	ctx := t.Context()
	group := t.Name()
	t.Cleanup(func() { counters.Delete(metricsKey{false, group}) })
	var w RecomputeWorker
	meter := recomputeCounters(false, &group)
	meter.running.Store(true)
	if n, err := w.Process(ctx, &group, time.Now(), false); n != 0 || err != nil || RecomputeMetrics(false, &group)["busySkips"] != int64(1) {
		t.Fatal(n, err)
	}
	meter.running.Store(false)
	none, fail, ok, miss := rateRows(), testdb.Failure(), testdb.Written(1), testdb.Written(0)
	task := bson.M{"_id": "1", "targetId": "a", "targetType": "ASSET"}
	batch := rateRows(task)
	two := rateRows(task, bson.M{"_id": "2", "targetId": "b", "targetType": "ASSET"})
	for _, tc := range []struct {
		name  string
		steps []bson.D
		n     int
		fail  bool
	}{
		{"find", []bson.D{none, fail}, 0, true}, {"claim", []bson.D{none, batch, fail}, 0, true}, {"reload", []bson.D{none, batch, miss, fail}, 0, true},
		{"leased by peer", []bson.D{none, batch, miss, none}, 0, false},
		{"partial", []bson.D{none, two, ok, batch, none, ok, ok}, 1, false},
		{"failure", []bson.D{none, batch, ok, fail, ok, ok}, 1, true},
		{"finish error", []bson.D{none, batch, ok, none, fail}, 1, true},
		{"rerun", []bson.D{none, two, testdb.Written(2), none, ok, ok, ok}, 2, false},
		{"untracked", []bson.D{none, batch, ok, none, miss, ok}, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			w.Outbox.DB = db.DB
			n, err := w.Process(t.Context(), &group, time.Now(), true)
			if n != tc.n || (err != nil) != tc.fail || len(db.Commands) != len(tc.steps) {
				t.Fatal(n, err, len(db.Commands))
			}
			if tc.name == "failure" && db.Commands[4].Lookup("updates", "0", "u", "$set", "status").StringValue() != "failed" {
				t.Fatal(db.Commands)
			}
		})
	}
}

func TestRecomputeDependencies(t *testing.T) {
	none, fail, miss := rateRows(), testdb.Failure(), testdb.Written(0)
	ids := []string{"a"}
	var w RecomputeWorker
	w.Outbox.Routing.Workspaces = func(context.Context, *mongo.Database, []string) (map[string]jobs.Workspace, error) {
		return map[string]jobs.Workspace{"ws": {BaseID: "base"}}, nil
	}
	group := "group"
	run := func(name, kind string, scope bson.M, steps []bson.D, wantErr bool) {
		t.Run(name, func(t *testing.T) {
			db := ratingDB(t, steps...)
			w.Outbox.DB = db.DB
			m := &maintenance{db: db.DB, scope: scope}
			err := w.processBatch(t.Context(), &group, m, kind, ids, "worker")
			if (err != nil) != wantErr || len(db.Commands) < len(steps) {
				t.Fatal(err, len(db.Commands))
			}
		})
	}
	if err := w.processBatch(t.Context(), nil, nil, "", nil, ""); err != nil {
		t.Fatal(err)
	}
	event := rateRows(bson.M{"_id": "e", "sourceId": "e", "title": "Walk"})
	run("event", "EVENT", nil, []bson.D{none}, false)
	run("event failure", "EVENT", bson.M{}, []bson.D{fail}, true)
	run("queue failure", "EVENT", nil, []bson.D{event, none, miss, none, fail}, true)
	run("config people failure", "CONFIG", nil, []bson.D{fail}, true)
	run("config event failure", "CONFIG", nil, []bson.D{none, fail}, true)
	run("config refresh", "CONFIG", nil, []bson.D{none, event, none, miss, none}, false)
	run("user apply", "USER", nil, []bson.D{fail}, true)
	run("user scores", "USER", nil, []bson.D{none, none, none, fail}, true)
	member := rateRows(bson.M{"ownerType": "event", "ownerId": "e", "userId": "a", "role": "Member"})
	hosted := rateRows(bson.M{"sourceId": "e", "workspaceGroupId": "ws"})
	dep := []bson.D{member, hosted, none, none}
	run("related config", "USER", nil, append(slices.Clone(dep), fail), true)
	run("related queue", "USER", nil, append(slices.Clone(dep), none, fail), true)
	run("related", "USER", nil, dep, false)
	run("default", "USER", nil, []bson.D{member, none, none, none}, false)
	db := testdb.Offline(t, member, none, none, none, none, fail)
	w.Outbox.DB = db.DB
	if err := w.processBatch(t.Context(), nil, &maintenance{db: db.DB}, "USER", ids, "worker"); err == nil || len(db.Commands) != 6 || db.Commands[5].Lookup("find").StringValue() != taskCollection {
		t.Fatal(err, len(db.Commands))
	}
	asset := rateRows(bson.M{"_id": "a", "assetId": "asset", "ownerUserId": "a", "workspaceGroupId": "ws", "status": "A"})
	conflict := []bson.D{none, none, asset, none, rateRows(bson.M{"userId": "a", "profileStatus": "deleted"}), miss}
	run("lost status", "USER", nil, append(slices.Clone(conflict), fail), true)
	run("retry status", "USER", nil, conflict, false)
	w.Outbox.Routing.Workspaces = func(context.Context, *mongo.Database, []string) (map[string]jobs.Workspace, error) {
		return nil, errors.New("routing")
	}
	run("scope error", "EVENT", nil, nil, true)
}
