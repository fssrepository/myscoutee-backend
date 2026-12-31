package websocket

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"
	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	auth "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/controller"
	account "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
	"github.com/fssrepository/myscoutee-base/server/go/domain/notifications/document"
	jobs "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/service"
	"github.com/fssrepository/myscoutee-base/server/go/domain/platform/config"
)

const path = "/admin/notifications/ws"

func TestAdminSocketRejectsInvalidRequestsBeforeSubscription(t *testing.T) {
	mux := http.NewServeMux()
	Register(t.Context(), mux, &auth.Auth{}, nil)
	if _, pattern := mux.Handler(httptest.NewRequest("GET", path, nil)); pattern != "GET "+path {
		t.Fatal(pattern)
	}
	for _, tc := range []struct {
		name, query    string
		demo, registry bool
		want           int
	}{
		{"invalid query", "?bad=%xx", false, false, 400}, {"not an admin", "", false, true, 403}, {"another database", "", true, false, 403}, {"missing upgrade", "", true, true, 426},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, testdb.Rows("users"))
			accounts := account.Accounts{Sessions: account.Sessions{DB: db.DB, Demo: tc.demo}, Config: &config.Runtime{}}
			registries := []*jobs.NotificationRuleRegistry{{}}
			if tc.registry {
				registries = append(registries, &jobs.NotificationRuleRegistry{DB: db.DB})
			}
			w := httptest.NewRecorder()
			notificationHandler(t.Context(), registries, acceptSocket)(w, httptest.NewRequest("GET", path+tc.query, nil), accounts, &account.Principal{})
			if w.Code != tc.want {
				t.Fatal(w.Code, w.Body.String())
			}
		})
	}
}

type recordingSocket struct {
	t            *testing.T
	fail, closed bool
	sent         []string
	release      chan struct{}
}

func (s *recordingSocket) CloseNow() error                               { s.closed = true; return nil }
func (s *recordingSocket) CloseRead(ctx context.Context) context.Context { return ctx }
func (s *recordingSocket) Write(ctx context.Context, kind websocket.MessageType, data []byte) error {
	var event struct{ RuleKey string }
	deadline, ok := ctx.Deadline()
	if !ok || time.Until(deadline) != 10*time.Second || kind != websocket.MessageText || json.Unmarshal(data, &event) != nil {
		s.t.Error("unexpected frame", string(data), kind, deadline)
	}
	s.sent = append(s.sent, event.RuleKey)
	if s.release != nil {
		<-s.release
	}
	if s.fail {
		return errors.New("write failed")
	}
	return nil
}

func TestAdminSocketFiltersWorkspacesAndClosesOnExit(t *testing.T) {
	for _, mode := range []string{"cancel", "write failure", "slow consumer"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				group := "myscoutee-work"
				db := testdb.Offline(t, testdb.Rows("users", bson.M{"workspaceGroupId": group}))
				registry := &jobs.NotificationRuleRegistry{DB: db.DB}
				conn := &recordingSocket{t: t, fail: mode == "write failure"}
				a := account.Accounts{Sessions: account.Sessions{DB: db.DB, Demo: true}, Config: &config.Runtime{}}
				handler := notificationHandler(ctx, []*jobs.NotificationRuleRegistry{registry}, func(http.ResponseWriter, *http.Request) (notificationSocket, error) { return conn, nil })
				go handler(httptest.NewRecorder(), httptest.NewRequest("GET", path, nil), a, &account.Principal{})
				synctest.Wait()
				registry.Broadcast(&document.NotificationRuleConfig{RuleKey: "global"})
				registry.Broadcast(&document.NotificationRuleConfig{BaseGroupID: &group, RuleKey: "scoped"})
				synctest.Wait()
				if len(conn.sent) != 1 || conn.sent[0] != "scoped" {
					t.Fatal(conn.sent)
				}
				switch mode {
				case "cancel":
					cancel()
				case "slow consumer":
					conn.release = make(chan struct{})
					for range 40 {
						registry.Broadcast(&document.NotificationRuleConfig{BaseGroupID: &group, RuleKey: "burst"})
					}
					close(conn.release)
				}
				synctest.Wait()
				if !conn.closed {
					t.Fatal("socket not closed")
				}
			})
		})
	}
}
