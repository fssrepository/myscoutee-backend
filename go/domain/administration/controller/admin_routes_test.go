package controller

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	groups "github.com/fssrepository/myscoutee-backend/go/domain/groups/api"
	"github.com/fssrepository/myscoutee-backend/go/domain/help/config"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"github.com/fssrepository/myscoutee-base/server/go/common/redis"
	auth "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/controller"
	account "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
	chat "github.com/fssrepository/myscoutee-base/server/go/domain/chat/controller"
	localization "github.com/fssrepository/myscoutee-base/server/go/domain/localization/service"
	jobs "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/service"
	platform "github.com/fssrepository/myscoutee-base/server/go/domain/platform/config"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

type testAdmin struct {
	accounts account.Accounts
	message  *string
}

func (a testAdmin) Require(f auth.AuthHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { f(w, r, a.accounts, &account.Principal{}) }
}
func (a testAdmin) RequestMessage(*mongo.Database, *http.Request, string) *string { return a.message }

func adminRoutes(t *testing.T, db *testdb.Mock, demo, registered bool, msg *string) *http.ServeMux {
	t.Helper()
	t.Setenv("ADMIN_STATS_ENABLED", "false")
	mux := http.NewServeMux()
	a := testAdmin{message: msg}
	a.accounts.Config = &platform.Runtime{}
	a.accounts.DB, a.accounts.Demo = db.DB, demo
	labels := map[*mongo.Database]*localization.Cache{db.DB: localization.Consumer(func(context.Context, string, string, string) (localization.Bundle, error) {
		return localization.Bundle{Lang: "en", Data: map[string]string{"stats.kpi.profile.visibility.caption": "{public} public", "admin.jobs.run.detail.rule.not.found": "missing"}}, nil
	})}
	client := redis.Client{}
	RegisterStats(mux, a, labels)
	RegisterAffinityGraph(mux, a)
	RegisterHelp(mux, a, config.Documents(), client)
	RegisterIdeas(mux, a, config.Documents(), nil, client)
	RegisterParams(mux, a, labels, client)
	RegisterModeration(mux, a, chat.ChatState{}, nil, client)
	registries := []*jobs.NotificationRuleRegistry{{}}
	if registered {
		registries = append(registries, &jobs.NotificationRuleRegistry{DB: db.DB, Demo: true})
	}
	RegisterNotifications(t.Context(), mux, a, registries, nil, chat.ChatState{}, labels)
	return mux
}

func adminRequest(mux *http.ServeMux, method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "/admin/"+path, strings.NewReader(body))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

func TestAdminAccess(t *testing.T) {
	db := testdb.Offline(t)
	mux := adminRoutes(t, db, false, false, nil)
	for _, path := range []string{"stats", "affinity-graph/full", "help", "ideas", "params", "dashboard", "notifications"} {
		if w := adminRequest(mux, "GET", path, ""); w.Code != 403 {
			t.Error(path, w.Code)
		}
	}
	for _, path := range []string{"help/revisions", "ideas", "params", "users/u/warn", "notifications"} {
		if w := adminRequest(mux, "POST", path, "{"); w.Code != 400 {
			t.Error(path, w.Code)
		}
	}
	p := &account.Principal{}
	p.Email = " a@example.org "
	if contentAuthor(account.Accounts{Config: &platform.Runtime{StartupFirebase: true}}, p, "") != "a@example.org" || contentAuthor(account.Accounts{}, nil, " actor ") != "actor" {
		t.Fatal("author")
	}
}

func adminValue(row bson.M) bson.D { return bson.D{{Key: "ok", Value: 1}, {Key: "value", Value: row}} }

func TestAdminRoutes(t *testing.T) {
	fail, empty, w := testdb.Failure(), testdb.Rows("data"), testdb.Written(1)
	revision := testdb.Rows("revisions", bson.M{"_id": "r", "lang": "en", "version": 2})
	for _, tc := range []struct {
		method, path, body string
		steps              []bson.D
		status             int
		contains           string
	}{
		{"GET", "stats", "", []bson.D{empty}, 200, "0 public"},
		{"GET", "monitoring", "", []bson.D{fail}, 500, ""},
		{"GET", "affinity-graph/meta?minWeight=x", "", nil, 400, ""},
		{"GET", "affinity-graph/meta?depth=x", "", nil, 400, ""},
		{"GET", "affinity-graph/meta?minWeight=0&maxWeight=1&limit=2", "", []bson.D{testdb.Rows("layouts", bson.M{"layoutVersion": "v1"})}, 200, "v1"},
		{"GET", "affinity-graph/meta?view=initial&limit=20", "", []bson.D{testdb.Rows("layouts", bson.M{"layoutVersion": "v1"}), testdb.Rows("nodes")}, 200, "forests"},
		{"GET", "affinity-graph/full", "", []bson.D{fail}, 500, ""},
		{"GET", "ideas?pageSize=bad", "", nil, 400, ""},
		{"GET", "ideas?pageSize=&cursor=x", "", nil, 400, ""},
		{"GET", "ideas?pageSize=5", "", []bson.D{fail}, 500, ""},
		{"GET", "ideas", "", []bson.D{empty, empty}, 200, "["},
		{"POST", "ideas", "{}", []bson.D{fail}, 500, ""},
		{"DELETE", "ideas/post", "", []bson.D{adminValue(bson.M{"_id": "post"})}, 200, "post"},
		{"POST", "ideas/post/restore", "{}", []bson.D{fail}, 500, ""},
		{"GET", "privacy", "", []bson.D{empty, empty}, 200, "activeRevision"},
		{"GET", "privacy?view=editor", "", []bson.D{empty, empty, empty, empty}, 200, "explanation"},
		{"GET", "help?view=editor", "", []bson.D{empty, empty, fail}, 500, ""},
		{"GET", "explanation?view=editor", "", []bson.D{empty, empty}, 200, "activeRevision"},
		{"POST", "explanation/revisions", "{}", nil, 400, ""},
		{"POST", "terms/revisions/r/activate", "", []bson.D{revision, w, w, empty, empty}, 200, "activeRevision"},
		{"DELETE", "terms/revisions/r", "{}", []bson.D{revision, w, w, empty, empty}, 200, "activeRevision"},
		{"GET", "affinity-recompute/metrics", "", nil, 200, "{"},
		{"GET", "params", "", []bson.D{empty}, 200, "{"},
		{"GET", "params/jobs/history", "", []bson.D{fail}, 500, ""},
		{"POST", "params/jobs/revert", "", []bson.D{empty}, 200, "{"},
		{"POST", "params", "{}", []bson.D{fail}, 500, ""},
		{"GET", "dashboard", "", []bson.D{fail}, 503, ""},
		{"GET", "dashboard", "", []bson.D{testdb.Rows("users", bson.M{"n": 1}), empty, empty, empty, empty}, 200, "{"},
		{"POST", "notifications", "{}", []bson.D{empty, empty}, 200, "rules"},
		{"POST", "params/jobs/revert", `{"version":3}`, []bson.D{testdb.Rows("affinityConfigs", bson.M{"selected": bson.A{bson.M{"version": 3}}}), w, testdb.Rows("affinityRecomputeTasks", bson.M{"pendingCounterTracked": true}), w, empty, fail}, 500, ""},

		{"POST", "feedback/id/resolve", "", []bson.D{empty}, 404, ""},
		{"POST", "reports/id/resolve", "{}", []bson.D{fail}, 503, ""},
		{"POST", "users/u/unblock", "{}", []bson.D{testdb.Rows("users", bson.M{"_id": "u", "userId": "u"}), fail}, 503, ""},
		{"POST", "users/u/warn", "{}", []bson.D{testdb.Rows("userReports", bson.M{"n": 1}), testdb.Rows("users", bson.M{"_id": "u", "userId": "u"}), fail}, 503, ""},
		{"GET", "notifications", "", []bson.D{fail}, 503, ""},
		{"GET", "notifications/r/runtime", "", []bson.D{empty}, 200, ""},
		{"POST", "notifications/r/run", "{}", []bson.D{empty}, 200, "missing"},
		{"POST", "notifications", "", []bson.D{fail}, 503, ""},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			db := testdb.Offline(t, append([]bson.D{testdb.Rows("users")}, tc.steps...)...)
			var msg *string
			if tc.method == "DELETE" {
				msg = new("Revision {{version}}")
			}
			mux := adminRoutes(t, db, true, true, msg)
			response := adminRequest(mux, tc.method, tc.path, tc.body)
			if len(db.Commands) > len(tc.steps)+1 || response.Code != tc.status || !strings.Contains(response.Body.String(), tc.contains) {
				t.Errorf("status %d after %d queries: %.100s", response.Code, len(db.Commands), response.Body.String())
			}
		})
	}
	db := testdb.Offline(t, testdb.Rows("users"))
	if r := adminRequest(adminRoutes(t, db, true, false, nil), "GET", "notifications", ""); r.Code != 403 {
		t.Fatal(r.Code)
	}
}

func TestWorkspaceParams(t *testing.T) {
	group := groups.BaseIDs[0]
	profile := bson.M{"accountUserId": "admin-demo-ava", "workspaceGroupId": group, "hostTier": "Admin"}
	db := testdb.Offline(t, testdb.Rows("users", profile), testdb.Rows("users"), testdb.Rows("affinityConfigs"))
	r := adminRequest(adminRoutes(t, db, true, false, nil), "GET", "params?adminUserId=profile", "")
	if r.Code != 200 || len(db.Commands) != 3 || db.Commands[2].Lookup("pipeline", "0", "$match", "key").StringValue() != group {
		t.Fatal(r.Code, db.Commands)
	}
}
