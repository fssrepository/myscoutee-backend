package controller

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"github.com/fssrepository/myscoutee-base/server/go/common/redis"
	auth "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/controller"
	account "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
	"github.com/fssrepository/myscoutee-base/server/go/domain/platform/config"
	"go.mongodb.org/mongo-driver/v2/bson"
)

type rateSession struct {
	a account.Accounts
	p account.Principal
}

func (s *rateSession) Require(next auth.AuthHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { next(w, r, s.a, &s.p) }
}

func TestRateRequests(t *testing.T) {
	t.Setenv("ADMIN_STATS_ENABLED", "false")
	t.Setenv("MYSCOUTEE_CAMPAIGN_MEASUREMENT", "true")
	const (
		rates = "/activities/rates"
		page  = rates + "/page"
		query = page + "?userId=a&mode=single&direction=given"
		sync  = "/user-rates/sync"
		vote  = `{"rates":[{"id":"id","mode":"single","fromUserId":"a","toUserId":"b","scoreGiven":8}]}`
	)
	for _, tc := range []struct {
		name, path, body string
		status           int
	}{
		{"missing", rates, "", 400}, {"list", rates + "?userId=a", "", 200}, {"read error", rates + "?userId=a", "", 503},
		{"user", page, "", 400}, {"mode", page + "?userId=a", "", 400}, {"direction", page + "?userId=a&mode=single", "", 400},
		{"limit", query + "&limit=x", "", 400}, {"badge", query + "&socialBadgeEnabled=x", "", 400},
		{"page", query + "&limit=3&socialBadgeEnabled=true", "", 200}, {"read error", query, "", 503},
		{"actor", sync, "{}", 401}, {"decode", sync, "{", 400}, {"noop", sync, "{}", 200}, {"read error", sync, vote, 503}, {"demo", sync, vote, 200}, {"rated", sync, vote, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t)
			db.Respond = func(cmd string, body bson.M) bson.D {
				if tc.name == "read error" {
					return testdb.Failure()
				}
				if cmd == "find" || cmd == "aggregate" {
					if len(db.Commands) == 2 && tc.body == vote {
						return testdb.Rows("userRates", bson.M{"_id": "r", "syncKey": "id", "mode": "single", "ownerUserId": "a", "relatedUserId": "b", "scoreGiven": 8})
					}
					if len(db.Commands) == 1 && tc.body == vote {
						return testdb.Rows("users", bson.M{"userId": "a"}, bson.M{"userId": "b"})
					}
					return testdb.Rows(body[cmd].(string))
				}
				if cmd != "update" && cmd != "delete" && cmd != "insert" {
					t.Fatal(cmd)
				}
				return testdb.Written(1)
			}
			s := &rateSession{}
			s.a.DB, s.a.Config, s.a.Demo = db.DB, &config.Runtime{}, tc.name == "demo"
			if tc.name != "actor" {
				s.p.User = bson.M{"userId": "a"}
			}
			mux := http.NewServeMux()
			Register(mux, s, redis.Client{})
			w := httptest.NewRecorder()
			method := "GET"
			if tc.body != "" {
				method = "POST"
			}
			mux.ServeHTTP(w, httptest.NewRequest(method, tc.path, strings.NewReader(tc.body)))
			if w.Code != tc.status || (w.Header().Get("X-MyScoutee-Account-Event") == "rated") != (tc.name == "rated") {
				t.Fatal(w.Code, w.Header(), w.Body.String())
			}
			if tc.body == vote && tc.status == 200 && !strings.Contains(w.Body.String(), `"syncedRateIds":["id"]`) {
				t.Fatal(w.Body.String())
			}
		})
	}
}
