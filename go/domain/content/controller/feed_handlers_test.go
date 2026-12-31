package controller

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	auth "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/controller"
	account "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
	devices "github.com/fssrepository/myscoutee-base/server/go/domain/chat/controller"
	"github.com/fssrepository/myscoutee-base/server/go/domain/platform/config"
	"go.mongodb.org/mongo-driver/v2/bson"
)

type testContentAuth struct {
	a account.Accounts
	p account.Principal
}

func (a *testContentAuth) Require(f auth.AuthHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { f(w, r, a.a, &a.p) }
}
func contentRows(rows ...bson.M) bson.D { return testdb.Rows("data", rows...) }

func TestShareAndModerationRoutes(t *testing.T) {
	a := &testContentAuth{}
	a.a.Config = &config.Runtime{}
	a.a.Demo = true
	mux := http.NewServeMux()
	RegisterShareTokens(mux, a)
	RegisterContentModeration(mux, a, devices.ChatState{})
	empty, fail := contentRows(), testdb.Failure()
	const api = "/admin/content-moderation"
	const report = `{"kind":"adminHelp","entityId":"/member","sourceEntityId":"/chat","ownerUserId":"u"}`
	const payload = `{"kind":"event","entityId":"e"}`
	for _, tc := range []struct {
		path, body string
		steps      []bson.D
		status     int
		contains   string
	}{
		{"/share-tokens", report, []bson.D{testdb.Written(1), testdb.Written(1)}, 200, `"sourceToken":"myscoutee:token:`},
		{"/share-tokens", report, []bson.D{fail, testdb.Written(1)}, 200, `"token":""`},
		{"/share-tokens", report, []bson.D{testdb.Written(1), fail}, 200, `"sourceToken":""`},
		{"/share-tokens", report, []bson.D{fail, fail}, 503, ""},
		{"/share-tokens", `{"kind":"adminHelp","entityId":"/member"}`, []bson.D{testdb.Written(1)}, 200, "myscoutee:token:"},
		{"/share-tokens", "!", nil, 400, ""}, {"/share-tokens", "null", nil, 400, ""}, {"/share-tokens", payload, []bson.D{fail}, 503, ""}, {"/share-tokens", payload, []bson.D{testdb.Written(1)}, 200, "myscoutee:token:"},
		{"/share-tokens/resolve", "", nil, 400, ""}, {"/share-tokens/resolve?token=a", "", []bson.D{fail}, 503, ""}, {"/share-tokens/resolve?token=a", "", []bson.D{empty}, 200, ""},
		{"/share-tokens/resolve?token=a", "", []bson.D{contentRows(bson.M{"kind": "adminHelp", "expiresAtIso": "2099-01-01T00:00:00Z"})}, 200, "adminHelp"},
		{api, "", nil, 400, ""}, {api + "?adminUserId=", "", []bson.D{fail}, 503, ""}, {api + "?adminUserId=&pageSize=no", "", []bson.D{empty}, 400, ""},
		{api + "?adminUserId=", "", []bson.D{empty, empty, empty}, 200, "items"},
		{api + "/state?adminUserId=", "", []bson.D{empty, fail}, 503, ""}, {api + "/state?adminUserId=", "", []bson.D{empty, empty}, 200, "revision"},
		{api + "/settings", "!", nil, 400, ""}, {api + "/settings", "{}", []bson.D{empty}, 400, ""},
		{api + "/post/decision", "!", nil, 400, ""}, {api + "/post/decision", "{}", []bson.D{empty}, 400, ""},
		{api + "/post/detail?adminUserId=", "", []bson.D{empty, contentRows(bson.M{"category": "asset"}), empty}, 200, ""},
		{"/groups/g/content-moderation?adminUserId=", "", nil, 401, ""},
	} {
		method := "GET"
		if tc.body != "" {
			method = "POST"
		}
		a.a.DB = testdb.Offline(t, tc.steps...).DB
		out := httptest.NewRecorder()
		mux.ServeHTTP(out, httptest.NewRequest(method, tc.path, strings.NewReader(tc.body)))
		if out.Code != tc.status || !strings.Contains(out.Body.String(), tc.contains) {
			t.Fatal(tc.path, out.Code, out.Body.String())
		}
	}
}

func TestPhotoFeedHandlers(t *testing.T) {
	RegisterPhotoFeed(http.NewServeMux(), &auth.Auth{})
	u := bson.M{"userId": "u", "locationCoordinates": bson.M{"latitude": 1, "longitude": 1}}
	const path = "/activities/feed"
	for _, tc := range []struct {
		method, path, body string
		user               bson.M
		status             int
	}{
		{"GET", path, "", nil, 401}, {"GET", path, "", u, 400}, {"DELETE", path + "/p?userId=u", "", u, 404},
		{"GET", path + "?userId=u&pageSize=bad", "", u, 400}, {"GET", path + "?userId=u&status=accepted", "", u, 200},
		{"GET", path + "/events?userId=u&pageSize=5", "", u, 200},
		{"POST", path, "!", u, 400}, {"POST", path, "{}", u, 400}, {"POST", path + "/seen", "!", u, 400},
		{"POST", path + "/seen", "{}", u, 400}, {"POST", path + "/page", "{}", u, 400},
	} {
		r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		r.Pattern = tc.method + " " + r.URL.Path
		r.SetPathValue("id", "p")
		out := httptest.NewRecorder()
		a := account.Accounts{}
		a.DB = testdb.Offline(t, contentRows()).DB
		photoFeed(out, r, a, &account.Principal{User: tc.user})
		if out.Code != tc.status {
			t.Fatal(tc, out.Code)
		}
	}
}

func TestReviewActor(t *testing.T) {
	const base = "myscoutee-work"
	group := contentRows(bson.M{"groupType": "work", "policy": bson.M{"workspace": true}})
	admin := contentRows(bson.M{"role": "Admin", "status": "accepted"})
	user := contentRows(bson.M{"userId": "profile", "name": "Admin"})
	pending := contentRows(bson.M{"groupType": "work", "policy": bson.M{"workspace": true}, "lifecycleStatus": "under-review"})
	fail := testdb.Failure()
	for _, tc := range []struct {
		group       string
		demo, admin bool
		steps       []bson.D
		status      int
	}{
		{base, true, false, []bson.D{fail}, 503}, {base, false, true, []bson.D{fail}, 503},
		{base, true, true, []bson.D{contentRows(bson.M{"workspaceGroupId": base})}, 200},
		{base, true, false, []bson.D{user, fail}, 503}, {base, true, false, []bson.D{contentRows(bson.M{"workspaceGroupId": "custom"}), fail}, 503},
		{base, false, false, []bson.D{group, admin, user}, 200},
		{"custom", false, false, []bson.D{pending, admin, user}, 403}, {"custom", false, false, []bson.D{group, user, user}, 403},
		{"custom", false, false, []bson.D{group, admin, contentRows(bson.M{})}, 403},
	} {
		a := account.Accounts{Config: &config.Runtime{}}
		a.Demo = tc.demo
		a.DB = testdb.Offline(t, tc.steps...).DB
		p := &account.Principal{Admin: tc.admin, User: bson.M{"userId": "u"}}
		got, code := reviewActor(t.Context(), a, p, "admin-demo-ava", tc.group)
		if code != tc.status || code == 200 && got.ID == "" {
			t.Fatal(tc, code, got)
		}
	}
	for _, tc := range []struct {
		reply  bson.D
		status int
	}{{fail, 503}, {contentRows(), 404}, {user, 400}} {
		r := Review(testdb.Offline(t, tc.reply).DB, false, false, devices.ChatState{})
		if got := r.Notice(t.Context(), "u", nil); got != tc.status {
			t.Fatal(got)
		}
	}
}
