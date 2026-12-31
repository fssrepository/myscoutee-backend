package controller

import (
	"encoding/json"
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

func TestGroupHandlers(t *testing.T) {
	t.Setenv("ADMIN_STATS_ENABLED", "false")
	mux := http.NewServeMux()
	Register(mux, &auth.Auth{}, redis.Client{})
	user := bson.M{"userId": "me"}
	g := bson.M{"_id": "g", "ownerUserId": "me"}
	own := testdb.Rows("communityGroups", g)
	other := testdb.Rows("communityGroups", bson.M{"_id": "g", "ownerUserId": "other"})
	member := testdb.Rows("activityMembers", bson.M{"ownerId": "g", "status": "accepted", "role": "Admin", "userId": "me"})
	empty := testdb.Rows("activityMembers")
	missing := testdb.Rows("communityGroups")
	users := testdb.Rows("users", user)
	profiles := testdb.Rows("users")
	detail := []bson.D{member, own, users, profiles, empty}
	updated := bson.D{{Key: "ok", Value: 1}, {Key: "value", Value: g}}
	moderation := testdb.Rows("moderationItems", bson.M{"category": "group", "status": "accepted", "sourceId": "g"})
	edit := append([]bson.D{own, member, updated, testdb.Rows("moderationStates"), moderation, testdb.Written(1), users}, detail...)
	reportHandler := report(redis.Client{})
	inserted := bson.D{{Key: "ok", Value: 1}, {Key: "n", Value: 1}, {Key: "upserted", Value: bson.A{bson.M{"index": 0, "_id": "r"}}}}
	const cmd = `{"groupId":"g"}`
	const valid = `{"groupId":"g","details":"  report details  "}`
	const saveBody = `{"id":"g","name":"Group","visibility":"public","category":"sport","policy":{"requiredFields":[]}}`
	for _, tc := range []struct {
		name, path, body string
		handler          auth.AuthHandler
		code             int
		steps            []bson.D
	}{
		{"missing viewer", "", "", read, 400, nil},
		{"invalid size", "?userId=me&pageSize=x", "", read, 400, nil},
		{"page", "?userId=me&category=sport", "", read, 200, []bson.D{empty, missing}},
		{"bad sync", "/sync", "{", read, 400, nil},
		{"sync", "/sync", `{"bucket":"hosting","knownItems":[]}`, read, 200, []bson.D{empty, missing}},
		{"detail", "/g?userId=me", "", read, 200, detail},
		{"absent", "/g?userId=me", "", read, 404, []bson.D{empty, missing}},
		{"bad join", "/join", "{", join, 400, nil},
		{"missing group", "/join", "{}", join, 400, nil},
		{"unknown group", "/join", cmd, join, 404, []bson.D{missing}},
		{"joined", "/join", cmd, join, 200, append([]bson.D{own, member, users}, detail...)},
		{"missing account", "/workspaces", "", workspaces, 400, nil},
		{"lookup error", "/workspaces?userId=me", "", workspaces, 503, []bson.D{testdb.Failure()}},
		{"scoped workspaces", "/workspaces?userId=me&groupType=dating", "", workspaces, 200, []bson.D{member, own, profiles}},
		{"workspaces", "/workspaces?userId=me", "", workspaces, 200, []bson.D{member, own, profiles}},
		{"bad report", "/report", "{", reportHandler, 400, nil},
		{"no target", "/report", "{}", reportHandler, 400, nil},
		{"anonymous", "/report", cmd, reportHandler, 401, nil},
		{"unknown target", "/report", cmd, reportHandler, 404, []bson.D{missing}},
		{"own group", "/report", cmd, reportHandler, 403, []bson.D{own, member}},
		{"too short", "/report", cmd, reportHandler, 400, []bson.D{other, empty}},
		{"too long", "/report", `{"groupId":"g","details":"` + strings.Repeat("x", 2001) + `"}`, reportHandler, 400, []bson.D{other, empty}},
		{"report failure", "/report", valid, reportHandler, 503, []bson.D{other, empty, testdb.Failure()}},
		{"duplicate", "/report", valid, reportHandler, 200, []bson.D{other, empty, testdb.DuplicateKey()}},
		{"submitted", "/report", valid, reportHandler, 200, []bson.D{other, empty, inserted}},
		{"bad save", "", "{", save, 400, nil},
		{"invalid save", "", "{}", save, 400, nil},
		{"edit", "", saveBody, save, 200, edit},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			method := "GET"
			if tc.body != "" {
				method = "POST"
			}
			req := httptest.NewRequest(method, "/groups"+tc.path, strings.NewReader(tc.body))
			if _, pattern := mux.Handler(req); pattern == "" {
				t.Fatal("route missing")
			}
			if req.URL.Path == "/groups/g" {
				req.SetPathValue("id", "g")
			}
			principal := &account.Principal{User: user}
			if tc.name == "anonymous" {
				principal.User = nil
			}
			res := httptest.NewRecorder()
			tc.handler(res, req, account.Accounts{Sessions: account.Sessions{DB: db.DB}, Config: &config.Runtime{}}, principal)
			if res.Code != tc.code || len(db.Commands) != len(tc.steps) || res.Code == 200 && tc.path != "/report" && !json.Valid(res.Body.Bytes()) {
				t.Fatal(res.Code, res.Body.String(), len(db.Commands))
			}
			if tc.name == "submitted" && db.Commands[2].Lookup("updates", "0", "u", "$setOnInsert", "details").StringValue() != "report details" {
				t.Fatal(db.Commands)
			}
			if tc.name == "page" && db.Commands[1].Lookup("filter", "category").StringValue() != "sport" {
				t.Fatal(db.Commands)
			}
		})
	}
}
