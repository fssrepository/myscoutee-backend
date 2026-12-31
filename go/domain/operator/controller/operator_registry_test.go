package controller

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/operator/service"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	auth "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/controller"
	account "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
	localization "github.com/fssrepository/myscoutee-base/server/go/domain/localization/service"
	p "github.com/fssrepository/myscoutee-registry/registry/protocol"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

type operatorAccess struct{ db *mongo.Database }

func (a operatorAccess) RequireOperator(next auth.AuthHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var accounts account.Accounts
		accounts.DB = a.db
		next(w, r, accounts, &account.Principal{User: bson.M{"images": bson.A{1, "http://example.test", " https://example.test/pic "}}})
	}
}

func TestOperatorEndpoints(t *testing.T) {
	none := testdb.Rows("data")
	for _, tc := range []struct {
		method, path, body string
		want, reads        int
	}{
		{"GET", "registry?view=workspace", "", 200, 2},
		{"GET", "registry?view=workspace", "failed", 503, 1},
		{"GET", "registry?view=workspace", "PENDING", 200, 2},
		{"GET", "registry?view=workspace", "REGISTERED", 200, 3},
		{"GET", "announcements?view=community", "", 409, 2},
		{"GET", "announcements?view=community", "failed", 503, 1},
		{"GET", "registry", "", 200, 2}, {"POST", "registry/inspect", "{", 400, 0}, {"POST", "registry/inspect", "{}", 400, 0}, {"POST", "registry/register", "", 400, 0},
		{"POST", "registry/confirm", "{}", 409, 1}, {"POST", "registry/retry", "", 409, 1}, {"POST", "registry/disconnect", "", 503, 2},
		{"GET", "claim", "", 409, 1}, {"POST", "claim", "{", 400, 0}, {"POST", "claim", "null", 400, 0}, {"POST", "claim", "{}", 409, 1},
		{"POST", "claim/redeem", "{", 400, 0}, {"POST", "claim/redeem", "null", 400, 0}, {"POST", "claim/redeem", "{}", 409, 1},
		{"GET", "announcements?limit=invalid", "", 400, 0}, {"GET", "announcements?includeExpired=bad", "", 400, 0}, {"GET", "announcements?limit=3&includeExpired=yes", "", 409, 1}, {"GET", "announcements", "", 409, 1},
		{"GET", "leaderboard", "", 409, 1}, {"GET", "leaderboard/groups/%20/deployments", "", 400, 0}, {"GET", "leaderboard/groups/g/deployments", "", 409, 1},
		{"POST", "network/actions", "", 400, 0}, {"POST", "network/actions", "{", 400, 0}, {"POST", "network/actions", "{}", 400, 0}, {"POST", "network/actions", "{\"action\":\"" + p.OperatorActionClaim + "\"}", 400, 0}, {"POST", "network/actions", "{\"action\":\"withdraw\"}", 409, 1},
		{"POST", "claim/withdraw", "", 409, 1}, {"POST", "claim/client-token", "{}", 409, 1}, {"POST", "claim/client-token/revoke", "{}", 409, 1}, {"POST", "claim/group-link/revoke", "{}", 409, 1},
		{"POST", "deployment/deactivate", "", 409, 1}, {"POST", "deployment/reactivate", "", 409, 1},
		{"GET", "revenue/settlements", "", 409, 1}, {"GET", "revenue", "", 200, 3}, {"GET", "revenue/reports", "", 409, 1},
		{"POST", "revenue/reports/id/requeue", "", 409, 1}, {"POST", "revenue/synchronize", "", 200, 1},
		{"GET", "measurements/reports?size=101", "", 400, 0}, {"POST", "measurements/reports/id/requeue", "", 409, 1}, {"POST", "measurements/synchronize", "", 200, 1},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			replies := []bson.D{none, none, none}
			if tc.path == "registry/disconnect" {
				replies[1] = testdb.Failure()
			}
			if tc.method == "GET" && tc.body != "" {
				replies[0] = testdb.Rows("settings", bson.M{"enabled": true, "lifecycle": tc.body})
				if tc.body == "failed" {
					replies[0] = testdb.Failure()
				}
				tc.body = ""
			}
			db := testdb.Offline(t, replies...)
			mux := http.NewServeMux()
			labels := localization.Consumer(func(context.Context, string, string, string) (localization.Bundle, error) {
				return localization.Bundle{Lang: "en", Version: "v", Data: map[string]string{}}, nil
			})
			RegisterRegistry(mux, operatorAccess{db.DB}, map[*mongo.Database]*localization.Cache{db.DB: labels})
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, httptest.NewRequest(tc.method, "/operator/"+tc.path, strings.NewReader(tc.body)))
			if w.Code != tc.want || w.Header().Get("Cache-Control") != "no-store" || len(db.Commands) != tc.reads {
				t.Fatal(w.Code, w.Header(), w.Body.String(), len(db.Commands))
			}
			if tc.want == 200 {
				var data map[string]any
				if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil || len(data) == 0 || strings.HasSuffix(tc.path, "synchronize") && data["state"] != "DORMANT" {
					t.Fatal(data, err)
				}
			}
		})
	}
	if _, code := handleAction(service.OperatorRegistry{}, httptest.NewRequest("POST", "/unknown", nil)); code != 404 {
		t.Fatal(code)
	}
}
