package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	changes "github.com/fssrepository/myscoutee-base/server/go/common/config/mongo"
	jobs "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/service"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

type paymentSubscriptions map[string]changes.Subscription

func (s paymentSubscriptions) Watch(sub changes.Subscription) { s[sub.Name] = sub }

func jobRouting() jobs.Routing {
	return jobs.Routing{Workspaces: func(context.Context, *mongo.Database, []string) (map[string]jobs.Workspace, error) {
		return map[string]jobs.Workspace{"ws": {BaseID: "base"}}, nil
	}}
}
func paymentJob(key string) bson.M {
	return bson.M{"ruleKey": key, "enabled": true, "triggerKind": "timed", "timing": bson.M{"mode": "interval", "time": "00:00", "timezone": "UTC", "intervalAmount": 1, "intervalUnit": "minutes"}}
}

func TestPaymentJobSubscriptions(t *testing.T) {
	t.Setenv("ADMIN_STATS_ENABLED", "false")
	none, fail, written := payRows(), testdb.Failure(), testdb.Written(1)
	item := payRows(bson.M{"_id": "a", "userId": "u", "sourceId": "ev"})
	owner := payRows(bson.M{"userId": "u", "workspaceGroupId": "ws"})
	for _, key := range []string{RateRule, expiryRule, basketPurge} {
		cfg := paymentJob(key)
		rule, saved := payRows(cfg), payValue(cfg)
		run := func(name string, steps []bson.D, failed, scheduled bool) {
			t.Run(key+"/"+name, func(t *testing.T) {
				db := testdb.Offline(t, steps...)
				registry := &jobs.NotificationRuleRegistry{DB: db.DB}
				box := jobs.Outbox{DB: db.DB, Routing: jobRouting()}
				subs := paymentSubscriptions{}
				WatchExchangeRates(subs, registry, box)
				WatchCardExpiry(subs, registry, box)
				WatchBasketExpiry(subs, registry, box.Routing, func(context.Context, *mongo.Database, *string, string, string, string) error { return nil })
				next, err := subs[key].Run(t.Context())
				if (err != nil) != failed || next.IsZero() == scheduled || len(db.Commands) != len(steps) {
					t.Fatal(next, err, len(db.Commands), len(steps))
				}
			})
		}
		var prefix []bson.D
		if key == basketPurge {
			run("no reservations", []bson.D{none}, false, false)
			run("check", []bson.D{fail}, true, false)
			prefix = []bson.D{item}
		}
		with := func(steps ...bson.D) []bson.D { return append(prefix, steps...) }
		run("registry", with(fail), true, false)
		run("begin", with(rule, fail), true, true)
		if key == RateRule {
			run("backfill", with(rule, none, none), false, true)
			run("skip", with(rule, rule, saved, payRows(bson.M{}), saved), false, true)
		} else {
			run("idle", with(rule, none), false, true)
			run("none due", with(rule, rule, saved, none, saved), false, true)
			run("finish", with(rule, rule, saved, none, fail), true, true)
			if key == basketPurge {
				run("purged", with(rule, rule, saved, item, payRows(bson.M{"userId": "u"}), testdb.Written(0), written, saved), false, true)
			} else {
				cfg["baseGroupId"] = "base"
				run("expired", with(rule, rule, saved, item, owner, payRows(bson.M{"userId": "u", "blockedUserIds": bson.A{expiryActor}}), written, saved), false, true)
			}
		}
		run("scan", with(rule, rule, saved, fail, saved), true, true)
	}
}

func TestExchangeRateImport(t *testing.T) {
	t.Setenv("ADMIN_STATS_ENABLED", "false")
	config := payRows(bson.M{"payment": bson.M{"exchangeRateUrl": " https://rates.example "}})
	fail, w := testdb.Failure(), testdb.Written(1)
	for _, tc := range []struct {
		name    string
		steps   []bson.D
		success bool
	}{
		{"fetch", []bson.D{config}, false}, {"save", []bson.D{config, fail}, false}, {"backfill", []bson.D{config, w, fail}, false}, {"completed", []bson.D{config, w, payRows()}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := paymentJob(RateRule)
			steps := append([]bson.D{payValue(cfg)}, tc.steps...)
			db := testdb.Offline(t, append(steps, payValue(cfg))...)
			job := jobs.JobRule{Registry: &jobs.NotificationRuleRegistry{DB: db.DB}, Key: RateRule}
			run, err := job.Begin(t.Context(), jobs.ManualJob, "start", "actor", time.Now())
			if err != nil || run == nil {
				t.Fatal(err)
			}
			err = refreshExchangeRates(t.Context(), jobs.Outbox{DB: db.DB, Demo: true}, nil, run, func(_ context.Context, raw string, demo bool) ([]bson.M, error) {
				if raw != "https://rates.example" || !demo {
					t.Fatal(raw, demo)
				}
				if tc.name == "fetch" {
					return nil, invalidExchange
				}
				return []bson.M{{"_id": "2025-01-01", "rates": bson.M{"USD": "1.25"}}}, nil
			})
			fields := db.Commands[len(db.Commands)-1].Lookup("update", "$set").Document()
			n, status := fields.Lookup("runState.lastRunCount").AsInt64(), fields.Lookup("runState.lastRunStatus").StringValue()
			if (err == nil) != tc.success || tc.success && (n != 1 || status != "completed") || !tc.success && (n != 0 || status != "failed") {
				t.Fatal(n, status, err)
			}
		})
	}
}

func TestExpiredCardsBatch(t *testing.T) {
	rows := make([]bson.M, 100)
	for i := range rows {
		rows[i] = bson.M{"_id": bson.NewObjectID(), "userId": "u", "last4": "1234"}
	}
	owner := payRows(bson.M{"userId": "u", "workspaceGroupId": "ws"})
	for _, tc := range []struct {
		name    string
		changed int
		fail    bool
	}{
		{"unowned", 0, false}, {"notify", 0, true}, {"write", 0, true}, {"no change", 0, false}, {"next batch", 100, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "unowned" {
				db := testdb.Offline(t, payRows(bson.M{}), payRows(bson.M{"workspaceGroupId": "ws"}))
				if n, err := expireCards(t.Context(), jobs.Outbox{DB: db.DB, Routing: jobRouting()}, new("base"), 202510); n != 0 || err != nil {
					t.Fatal(n, err)
				}
				return
			}
			db := testdb.Offline(t)
			db.Respond = func(cmd string, body bson.M) bson.D {
				switch len(db.Commands) {
				case 1:
					return payRows(rows...)
				case 2:
					return owner
				}
				if cmd == "update" {
					if tc.name == "write" {
						return testdb.Failure()
					}
					return testdb.Written(tc.changed / 100)
				}
				if tc.name == "notify" {
					return testdb.Failure()
				}
				if body["find"] == "users" {
					return payRows(bson.M{"userId": "u", "blockedUserIds": bson.A{expiryActor}})
				}
				return payRows()
			}
			n, err := expireCards(t.Context(), jobs.Outbox{DB: db.DB, Routing: jobRouting()}, new("base"), 202510)
			if (err != nil) != tc.fail || n != tc.changed {
				t.Fatal(n, err)
			}
		})
	}
}

func TestPurgeBasketRespectsOwners(t *testing.T) {
	items := payRows(bson.M{"userId": "u", "sourceId": "ev", "_id": "one"}, bson.M{"userId": "u", "sourceId": "ev", "_id": bson.NewObjectID()}, bson.M{"userId": "v"})
	owner := payRows(bson.M{"userId": "u", "workspaceGroupId": "ws"})
	for _, tc := range []struct {
		name  string
		steps []bson.D
		calls int
		fail  bool
	}{
		{"missing", []bson.D{items, payRows()}, 0, false}, {"owners", []bson.D{items, testdb.Failure()}, 0, true}, {"expire", []bson.D{items, owner}, 1, true}, {"pair", []bson.D{items, owner, testdb.Written(0), testdb.Written(2)}, 1, false},
	} {
		db := testdb.Offline(t, tc.steps...)
		calls := 0
		count, err := purgeBasketItems(t.Context(), db.DB, jobRouting(), new("base"), "now", func(_ context.Context, _ *mongo.Database, _ *string, id, uid, at string) error {
			calls++
			if id != "ev" || uid != "u" || at != "now" {
				t.Fatal(id, uid, at)
			}
			if tc.name == "expire" {
				return errors.New("expire")
			}
			return nil
		})
		if (err != nil) != tc.fail || calls != tc.calls || tc.name == "pair" && count != 2 {
			t.Fatal(tc.name, count, err, calls)
		}
	}
}

func TestMembershipExpiryRechecksBasket(t *testing.T) {
	for _, tc := range []struct {
		name          string
		item          dto.CheckoutBasketItem
		refresh, fail bool
	}{
		{"empty", dto.CheckoutBasketItem{}, false, false}, {"load", dto.CheckoutBasketItem{}, false, true},
		{"pay", dto.CheckoutBasketItem{Status: "pay"}, false, false}, {"future", dto.CheckoutBasketItem{ExpiresAtISO: "2099"}, false, false},
		{"refresh", dto.CheckoutBasketItem{}, true, true}, {"affinity", dto.CheckoutBasketItem{}, true, true}, {"expired", dto.CheckoutBasketItem{ExpiresAtISO: "2000"}, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := payHistoryDB(t, payRows(bson.M{"status": "pending", "_id": "m"}))
			if tc.name == "empty" {
				db = payHistoryDB(t)
			}
			called := false
			fallback := db.Respond
			db.Respond = func(cmd string, body bson.M) bson.D {
				if called && tc.name == "affinity" {
					return testdb.Failure()
				}
				if cmd == "findAndModify" {
					return payValue(bson.M{})
				}
				return fallback(cmd, body)
			}
			expire := MembershipExpiry(func(_ context.Context, _ *mongo.Database, ids []string) error {
				called = true
				if len(ids) != 1 || ids[0] != "u" {
					t.Fatal(ids)
				}
				if tc.name == "refresh" {
					return errors.New("refresh")
				}
				return nil
			}, func(context.Context, *mongo.Database, string, string) (*dto.CheckoutBasket, error) {
				if tc.name == "empty" {
					return nil, nil
				}
				basket := &dto.CheckoutBasket{Items: []dto.CheckoutBasketItem{tc.item}}
				if tc.name == "load" {
					return basket, errors.New("load")
				}
				return basket, nil
			})
			err := expire(t.Context(), db.DB, nil, "ev", "u", "2026")
			if (err != nil) != tc.fail || called != tc.refresh {
				t.Fatal(err, called, len(db.Commands))
			}
		})
	}
}
