package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	community "github.com/fssrepository/myscoutee-backend/go/domain/community/service"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"github.com/fssrepository/myscoutee-base/server/go/common/bootstrap"
	changes "github.com/fssrepository/myscoutee-base/server/go/common/config/mongo"
	"github.com/fssrepository/myscoutee-base/server/go/common/redis"
	accounts "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
	messages "github.com/fssrepository/myscoutee-base/server/go/domain/localization/service"
	storage "github.com/fssrepository/myscoutee-base/server/go/domain/media/service"
	jobs "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/service"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func TestServerStartup(t *testing.T) {
	run, fatal := runServer, startupFailure
	t.Cleanup(func() { runServer, startupFailure = run, fatal })
	failure := errors.New("startup failure")
	for _, result := range []error{nil, failure} {
		calls := 0
		runServer = func(apk string, steps ...bootstrap.Register) error {
			calls++
			if apk != "1" || len(steps) != 5 {
				t.Fatal(apk, len(steps))
			}
			for _, step := range steps {
				if step == nil {
					t.Fatal("missing startup step")
				}
			}
			return result
		}
		failed := false
		startupFailure = func(args ...any) {
			if len(args) != 1 || args[0] != failure {
				t.Fatal(args...)
			}
			failed = true
		}
		main()
		if calls != 1 || failed != (result != nil) {
			t.Fatal(calls, failed)
		}
	}
}
func startupDB(t *testing.T, f *testdb.Mock) bootstrap.Databases {
	t.Helper()
	// Keep the session reader offline even while registering the chat routes.
	streams := redis.New("127.0.0.1:0")
	if err := streams.Close(); err != nil {
		t.Fatal(err)
	}
	return bootstrap.Databases{Redis: streams, Real: f.DB, Demo: f.DB, Changes: map[*mongo.Database]*changes.Changes{f.DB: {}}}
}
func TestDatabaseStartup(t *testing.T) {
	run := func(fail int) (int, error) {
		f := testdb.Offline(t)
		f.Respond = func(cmd string, body bson.M) bson.D {
			if len(f.Commands) == fail {
				return testdb.Failure()
			}
			switch cmd {
			case "find", "listIndexes", "aggregate":
				return testdb.Rows(body[cmd].(string))
			case "createIndexes", "update", "delete", "dropIndexes":
				return testdb.Written(1)
			default:
				t.Fatal(cmd, body)
				return nil
			}
		}
		err := initializeDatabase(t.Context(), http.NewServeMux(), startupDB(t, f))
		return len(f.Commands), err
	}
	count, err := run(0)
	if err != nil || count == 0 {
		t.Fatal(count, err)
	}
	for i := 1; i <= count; i++ {
		if n, err := run(i); err == nil || n != i {
			t.Fatalf("failure at %d of %d: %d commands, %v", i, count, n, err)
		}
	}
}
func TestChatHooks(t *testing.T) {
	ctx := t.Context()
	hooks := chatHooks{firebase: func() bool { return false }}
	actor := testdb.Rows("users", bson.M{"userId": "admin", "hostTier": "Admin"})
	f := testdb.Offline(t, actor, testdb.Rows("chatMessages", bson.M{"id": "original", "text": "previous"}), actor, testdb.Failure(), testdb.Failure())
	if err := hooks.support(ctx, f.DB, false, nil, nil); err == nil {
		t.Fatal("missing support target")
	}
	if err := hooks.support(ctx, f.DB, false, bson.M{"userId": "user"}, bson.M{"adminUserId": "admin", "text": "Reply", "id": "original"}); err != nil {
		t.Fatal(err)
	}
	if err := hooks.caseSync(&jobs.NotificationRuleRegistry{DB: f.DB})(ctx, &community.CaseConversation{ID: "case"}); err == nil {
		t.Fatal("missing users")
	}
	if code := hooks.removal(redis.Client{})(ctx, jobs.Outbox{DB: f.DB}, bson.M{"userId": "user"}, "event", "target"); code != 503 {
		t.Fatal(code)
	}
}
func TestAccountRoutes(t *testing.T) {
	for k, v := range map[string]string{
		"FIREBASE_ENABLED": "false", "MEMBER_USER": "", "MYSCOUTEE_VERSION": "test", "OPERATOR_UPDATE_ENABLED": "false", "OPERATOR_UPDATE_MONITOR_ENABLED": "false", "AFFINITY_RECOMPUTE_ENABLED": "false", "ADMIN_STATS_ENABLED": "false", "EMAIL_ENABLED": "false", "AUTH_MAX_ACTIVE_SESSIONS": "-1", "OUTBOUND_RETRY_MAX_WORKERS": "1", "OUTBOUND_RETRY_INITIAL_DELAY_MS": "1", "ADMIN_STATS_SIGNAL_PUSH_DELAY_MS": "3600000", "OPERATOR_UPDATE_DOWNLOAD_TIMEOUT": "",
	} {
		t.Setenv(k, v)
	}
	for _, stage := range []string{"translations", "sessions", "retries", "integrationWebhookRetries", "affinityAdminSignalOutboxRetries", "deletions", "mediaDeletionRetries", "updates", "success"} {
		t.Run(stage, func(t *testing.T) {
			switch stage {
			case "sessions":
				t.Setenv("AUTH_MAX_ACTIVE_SESSIONS", "0")
			case "retries":
				t.Setenv("OUTBOUND_RETRY_MAX_WORKERS", "0")
			case "updates":
				t.Setenv("OPERATOR_UPDATE_DOWNLOAD_TIMEOUT", "0s")
			}
			f := testdb.Offline(t)
			f.Respond = func(cmd string, body bson.M) bson.D {
				if stage == "translations" || body[cmd] == stage {
					return testdb.Failure()
				}
				switch cmd {
				case "find":
					return testdb.Rows(body[cmd].(string))
				case "createIndexes":
					return testdb.Written(1)
				default:
					t.Fatal(cmd, body)
					return nil
				}
			}
			db := startupDB(t, f)
			var started []string
			workers := accountWorkers{
				graph: func(_ context.Context, r *jobs.NotificationRuleRegistry, c *messages.Cache) {
					if r.DB != db.Real || c == nil {
						t.Fatal("graph")
					}
					started = append(started, "graph")
				},
				deletions: func(_ context.Context, r []*jobs.NotificationRuleRegistry, store storage.ObjectStore, separate bool) ([]storage.MediaDeletionWorker, error) {
					if !separate || len(r) != 1 {
						t.Fatal("deletion queue")
					}
					if stage == "deletions" {
						return nil, errors.New("deletions")
					}
					started = append(started, "deletions")
					return []storage.MediaDeletionWorker{{Registry: r[0], MediaDeletionProcessor: storage.MediaDeletionProcessor{DB: r[0].DB, Store: store, SeparateRetryQueue: true}}}, nil
				},
				purge: func(p accounts.DeletedAccountPurge, _ context.Context, r []*jobs.NotificationRuleRegistry) {
					if p.Product == nil || p.Chat == nil || len(r) != 1 {
						t.Fatal("purge")
					}
					started = append(started, "purge")
				},
				warning: func(w accounts.DeletedAccountWarning, _ context.Context, r []*jobs.NotificationRuleRegistry) {
					if w.Labels[r[0].DB] == nil {
						t.Fatal("warning")
					}
					started = append(started, "warning")
				},
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			mux := http.NewServeMux()
			register := workers.register
			if stage == "translations" {
				register = accountRoutes
			}
			err := register(ctx, mux, db)
			if (err == nil) != (stage == "success") {
				t.Fatalf("%v after %d commands, workers %v", err, len(f.Commands), started)
			}
			if stage == "success" {
				if !slices.Equal(started, []string{"graph", "deletions", "purge", "warning"}) {
					t.Fatal(started)
				}
				for _, path := range []string{"/operator/updates", "/navigator/contacts", "/payment-methods", "/landing/sitemap.xml", "/admin/notifications/ws"} {
					if _, pattern := mux.Handler(httptest.NewRequest("GET", path, nil)); pattern == "" {
						t.Error(path)
					}
				}
			}
		})
	}
}
