package controller

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	auth "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/controller"
	account "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestCampaignRoutesAndInputValidation(t *testing.T) {
	mux := http.NewServeMux()
	Register(mux, &auth.Auth{})
	user := bson.M{"workspaceGroupId": "space", "accountUserId": "account", "userId": "me"}
	space := testdb.Rows("communityGroups", bson.M{"groupType": "work", "policy": bson.M{"workspace": true}})
	member := testdb.Rows("activityMembers", bson.M{})
	viewer := testdb.Rows("users", user)
	empty := testdb.Rows("campaigns")
	item := testdb.Rows("campaigns", bson.M{"_id": "a", "ownerUserId": "me", "status": "draft"})
	writeOK := testdb.Written(1)
	for _, tc := range []struct {
		name, method, url, id, body string
		code                        int
		steps                       []bson.D
	}{
		{"missing query", "GET", "/campaigns", "", "", 400, nil},
		{"anonymous", "GET", "/campaigns?userId=me", "", "", 401, nil},
		{"anonymous write", "POST", "/campaigns", "", "{}", 401, nil},
		{"no target", "GET", "/campaigns/history?userId=me", "", "", 400, nil},
		{"size", "GET", "/campaigns?userId=me&pageSize=bad", "", "", 400, nil},
		{"detail", "GET", "/campaigns/a?userId=me", "a", "", 200, []bson.D{item, viewer}},
		{"history", "GET", "/campaigns/history?userId=me&targetUserId=u", "", "", 404, []bson.D{testdb.Rows("users")}},
		{"list", "GET", "/campaigns?userId=me&pageSize=4", "", "", 200, []bson.D{empty}},
		{"bad action", "POST", "/campaigns/a/action", "a", "{", 400, nil},
		{"bad request", "POST", "/campaigns", "", "[", 400, nil},
		{"incomplete", "POST", "/campaigns", "", "{}", 400, nil},
		{"publish", "POST", "/campaigns/a/action", "a", `{"action":"publish"}`, 200, []bson.D{item, writeOK, writeOK, writeOK, viewer}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.url, strings.NewReader(tc.body))
			_, req.Pattern = mux.Handler(req)
			if req.Pattern == "" {
				t.Fatal("route missing")
			}
			req.SetPathValue("id", tc.id)
			p := &account.Principal{}
			var steps []bson.D
			if tc.code != 401 && tc.name != "missing query" {
				steps = append([]bson.D{space, member, viewer}, tc.steps...)
				p.User = user
			}
			db := testdb.Offline(t, steps...)
			a := account.Accounts{Sessions: account.Sessions{DB: db.DB}}
			w := httptest.NewRecorder()
			fn := read
			if tc.method == "POST" {
				fn = write
			}
			fn(w, req, a, p)
			if w.Code != tc.code || len(db.Commands) != len(steps) {
				t.Fatal(w.Code, db.Commands)
			}
			if tc.code == 200 {
				var response map[string]any
				if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
					t.Fatal(err)
				}
				if tc.id != "" && response["id"] != "a" || tc.name == "publish" && response["status"] != "published" || tc.name == "list" && response["total"] != float64(0) {
					t.Fatal(response)
				}
			}
		})
	}
}
