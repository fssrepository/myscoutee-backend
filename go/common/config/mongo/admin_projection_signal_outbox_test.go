package mongo

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"github.com/fssrepository/myscoutee-backend/go/common/delivery"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"github.com/fssrepository/myscoutee-base/server/go/common/bootstrap"
	changes "github.com/fssrepository/myscoutee-base/server/go/common/config/mongo"
	support "github.com/fssrepository/myscoutee-base/server/go/common/transport"
	"github.com/fssrepository/myscoutee-base/server/go/common/util"
	jobs "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/service"
)

func signalWorker(t *testing.T) *delivery.OutboundRetryWorker {
	t.Helper()
	t.Setenv("OUTBOUND_RETRY_MAX_WORKERS", "1")
	t.Setenv("OUTBOUND_RETRY_INITIAL_DELAY_MS", "500")
	worker, err := delivery.NewWorker(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return worker
}

func TestSignalProducerConfigurationAndTimer(t *testing.T) {
	const prefix = "MYSCOUTEE_REMOTE_OPERATIONAL_TELEMETRY_"
	t.Setenv(prefix+"URL", "")
	if err := StartProducer(t.Context(), bootstrap.Databases{}, nil, "events"); err == nil {
		t.Fatal("missing endpoint")
	}
	t.Setenv(prefix+"URL", "https://example.invalid")
	t.Setenv(prefix+"COMMAND_TOKEN", strings.Repeat("a", 48))
	t.Setenv("OUTBOUND_RETRY_MAX_WORKERS", "0")
	if err := StartProducer(t.Context(), bootstrap.Databases{}, nil, "events"); err == nil {
		t.Fatal("invalid worker count")
	}
	w := signalWorker(t)
	for _, delay := range []string{"abc", "0", "9223372036854775807"} {
		t.Setenv("ADMIN_STATS_SIGNAL_PUSH_DELAY_MS", delay)
		if err := StartProjectionSignals(t.Context(), bootstrap.Databases{}, nil, w); err == nil {
			t.Fatal(delay)
		}
	}
	t.Setenv("ADMIN_STATS_SIGNAL_PUSH_DELAY_MS", "5")
	if err := StartProducer(t.Context(), bootstrap.Databases{}, nil, "other"); err == nil {
		t.Fatal("unknown producer")
	}
	for _, mode := range []string{"local", "index failed", "timer"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				db := testdb.Offline(t)
				databases := bootstrap.Databases{Changes: map[*mongo.Database]*changes.Changes{db.DB: {}}}
				registries := []*jobs.NotificationRuleRegistry{{DB: db.DB}}
				reads := 0
				db.Respond = func(cmd string, body bson.M) bson.D {
					if mode == "index failed" {
						return testdb.Failure()
					}
					if cmd == "createIndexes" {
						return testdb.Written(1)
					}
					reads++
					if cmd != "find" || body["find"] != "eventAdminSignalOutbox" {
						t.Errorf("unexpected command %s", cmd)
					}
					switch reads {
					case 1:
						return testdb.Rows("eventAdminSignalOutbox")
					case 3:
						cancel()
					}
					return testdb.Failure()
				}
				if mode == "timer" {
					if err := StartProducer(ctx, databases, registries, "events"); err != nil {
						t.Fatal(err)
					}
					time.Sleep(16 * time.Millisecond)
					synctest.Wait()
					if reads != 3 {
						t.Fatalf("timer triggered %d reads", reads)
					}
				} else {
					err := StartProjectionSignals(ctx, databases, registries, signalWorker(t))
					cancel()
					synctest.Wait()
					if (err != nil) != (mode == "index failed") || mode == "local" && len(db.Commands) != 3 {
						t.Fatal(err, len(db.Commands))
					}
				}
			})
		})
	}
}

type signalTransport struct{ t *testing.T }

func (s signalTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	defer r.Body.Close()
	if r.Method != "POST" || !strings.HasSuffix(r.URL.Path, "/projection-inputs") {
		s.t.Fatal(r.Method, r.URL)
	}
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"handled":true}`))}, nil
}

func TestProjectionRedeliveryGuardsMonotonicRevisions(t *testing.T) {
	db := testdb.Offline(t, testdb.Written(1), testdb.Written(1))
	b := &projectionOutbox{producer: "affinity", collection: db.DB.Collection("outbox"), registry: &jobs.NotificationRuleRegistry{DB: db.DB}}
	sub := b.subscription("derived", []string{"userRates"}, nil, "derivedRevision")
	if next, err := sub.Run(t.Context()); err != nil || !next.IsZero() || sub.Name != "affinity-admin-derived" || db.Commands[0].Lookup("updates", "0", "u", "$inc", "derivedRevision").AsInt64() != 1 {
		t.Fatal(next, err, db.Commands)
	}
	for _, request := range []bson.M{nil, {"DERIVED": "1"}, {"QUEUES": int64(0)}, {"other": int32(1)}} {
		if err := b.redeliver(t.Context(), &delivery.OutboundRetryTask{Request: request}); !errors.Is(err, delivery.PermanentFailure) {
			t.Fatal(request, err)
		}
	}
	client, err := support.NewClient("https://example.invalid", strings.Repeat("t", 48), false, time.Second, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	b.remote = client.WithTransport(signalTransport{t})
	if err = b.redeliver(t.Context(), &delivery.OutboundRetryTask{Request: bson.M{"DERIVED": int32(2), "QUEUES": int64(4)}}); err != nil {
		t.Fatal(err)
	}
	receipt := db.Commands[1].Lookup("updates", "0", "u", "$max").Document()
	if receipt.Lookup("deliveredDerivedRevision").AsInt64() != 2 || receipt.Lookup("deliveredQueuesRevision").AsInt64() != 4 {
		t.Fatal(receipt)
	}
}

func TestFlushClaimsOnlyUndeliveredRevisions(t *testing.T) {
	t.Setenv("ADMIN_STATS_ENABLED", "false")
	const c = "eventAdminSignalOutbox"
	const rules = "notificationRuleConfigs"
	fail, write := testdb.Failure(), testdb.Written(1)
	state := testdb.Rows(c, bson.M{"derivedRevision": 3, "queuesRevision": 1, "deliveredQueuesRevision": 1})
	free := testdb.Rows(c + "Retries")
	rule := bson.M{"ruleKey": "events-admin-signals", "triggerKind": "scheduled_process", "enabled": true, "timing": bson.M{"mode": "interval", "time": "00:00", "timezone": "UTC"}}
	ready := testdb.Rows(rules, rule)
	saved := bson.D{{Key: "ok", Value: 1}, {Key: "value", Value: rule}}
	for _, tc := range []struct {
		name   string
		steps  []bson.D
		fail   bool
		finish string
	}{
		{"no state", []bson.D{testdb.Rows(c)}, false, ""},
		{"read failure", []bson.D{fail}, true, ""},
		{"already sent", []bson.D{testdb.Rows(c, bson.M{"derivedRevision": 1, "deliveredDerivedRevision": 2})}, false, ""},
		{"retry lookup", []bson.D{state, fail}, true, ""},
		{"retry already owned", []bson.D{state, testdb.Rows(c+"Retries", bson.M{"_id": "existing"})}, false, ""},
		{"schedules", []bson.D{state, free, fail}, true, ""},
		{"disabled", []bson.D{state, free, testdb.Rows(rules, bson.M{"ruleKey": "events-admin-signals"})}, false, ""},
		{"admission failure", []bson.D{state, free, ready, fail}, true, ""},
		{"claim failed", []bson.D{state, free, ready, ready, saved, fail, saved}, true, "failed"},
		{"claimed elsewhere", []bson.D{state, free, ready, ready, saved, testdb.DuplicateKey(), saved}, false, "completed"},
		{"delivery failed", []bson.D{state, free, ready, ready, saved, write, fail, write, write, saved}, false, "failed"},
		{"finish failed", []bson.D{state, free, ready, ready, saved, write, write, write, write, fail}, true, "completed"},
		{"delivered", []bson.D{state, free, ready, ready, saved, write, write, write, write, saved}, false, "completed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, append([]bson.D{write}, tc.steps...)...)
			registry := &jobs.NotificationRuleRegistry{DB: db.DB}
			box := projectionOutbox{producer: "events", collection: db.DB.Collection(c), registry: registry}
			q, err := signalWorker(t).Register(&changes.Changes{}, registry, c+"Retries", "admin-projection-signal", box.redeliver, nil)
			if err != nil {
				t.Fatal(err)
			}
			box.retry = q
			err = box.flush(t.Context())
			if (err != nil) != tc.fail || len(db.Commands) != len(tc.steps)+1 {
				t.Fatal(err, len(db.Commands), len(tc.steps)+1)
			}
			if tc.finish == "" {
				return
			}
			claim := db.Commands[6].Lookup("documents", "0").Document()
			if claim.Lookup("_id").StringValue() != util.ReceiptID("events{DERIVED=3}") || !claim.Lookup("request", "QUEUES").IsZero() {
				t.Fatal(claim)
			}
			finish := db.Commands[len(db.Commands)-1].Lookup("update", "$set").Document()
			if finish.Lookup("runState.currentStatus").StringValue() != tc.finish {
				t.Fatal(finish)
			}
			if tc.name == "delivered" && finish.Lookup("runState.lastRunCount").AsInt64() != 1 {
				t.Fatal(finish)
			}
			if tc.name == "delivery failed" && db.Commands[8].Lookup("updates", "0", "u", "$setOnInsert", "status").StringValue() != "retry" {
				t.Fatal(db.Commands[8])
			}
		})
	}
	id, payload := (projectionState{Derived: 3, Queues: 2}).pending("affinity")
	if id != util.ReceiptID("affinity{DERIVED=3, QUEUES=2}") || payload["QUEUES"] != int64(2) {
		t.Fatal(id, payload)
	}
}
