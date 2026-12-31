package controller

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"github.com/fssrepository/myscoutee-base/server/go/common/redis"
	auth "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/controller"
	"github.com/fssrepository/myscoutee-base/server/go/domain/accounts/dto"
	account "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
	"github.com/fssrepository/myscoutee-base/server/go/domain/platform/config"
	"go.mongodb.org/mongo-driver/v2/bson"
)

type testAssetAuth struct {
	a account.Accounts
	p account.Principal
}

func (a *testAssetAuth) Require(f auth.AuthHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { f(w, r, a.a, &a.p) }
}
func assetHandlers(t *testing.T) (*http.ServeMux, *testAssetAuth) {
	t.Helper()
	t.Setenv("ADMIN_STATS_ENABLED", "false")
	mux := http.NewServeMux()
	a := &testAssetAuth{}
	a.a.Config = &config.Runtime{}
	a.a.Demo = true
	a.p.UserID = "u"
	a.p.User = bson.M{"userId": "u"}
	Register(mux, a, redis.Client{})
	return mux, a
}
func assetReply(rows ...bson.M) bson.D { return testdb.Rows("assets", rows...) }
func requestAsset(t *testing.T, mux *http.ServeMux, path, body string, status int, contains string) {
	t.Helper()
	method := "GET"
	if body != "" {
		method = "POST"
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(method, "/assets"+path, strings.NewReader(body)))
	if rec.Code != status || !strings.Contains(rec.Body.String(), contains) {
		t.Errorf("%s %s: got %d %q, want %d containing %q", method, path, rec.Code, rec.Body.String(), status, contains)
	}
}

func TestAssetQueries(t *testing.T) {
	mux, a := assetHandlers(t)
	none, fail := assetReply(), testdb.Failure()
	for _, tc := range []struct {
		path, body string
		steps      []bson.D
		status     int
		contains   string
	}{
		{"/tickets?page=no", "", nil, 400, ""}, {"/tickets?pageSize=no", "", nil, 400, ""}, {"/tickets", "", []bson.D{fail}, 503, ""},
		{"/tickets", "", []bson.D{none, none, none}, 200, "total"}, {"/tickets/sync", "!", nil, 400, ""}, {"/tickets/sync", "{}", []bson.D{none, none, none}, 200, "{"},
		{"/tickets/validate", "!", nil, 400, ""}, {"/tickets/validate", `{"code":"TKT-12345678-0000-4000-8000-000000000000"}`, []bson.D{fail}, 503, ""}, {"/tickets/validate", "{}", nil, 200, "invalid_code"},
		{"/a/availability?page=bad", "", nil, 400, ""}, {"/a/availability/stats", "", []bson.D{fail}, 503, ""},
		{"/explore", "", nil, 400, ""}, {"/explore?type=Transport&pageSize=no", "", nil, 400, ""}, {"/explore?type=Transport", "", []bson.D{fail}, 503, ""},
		{"", "", []bson.D{fail}, 503, ""}, {"", "", []bson.D{none, none, none}, 200, "["},
		{"/a", "", []bson.D{fail}, 503, ""}, {"/a", "", []bson.D{none}, 200, ""},
		{"/a", "", []bson.D{assetReply(bson.M{"assetId": "a", "ownerUserId": "u", "title": "Bicycle"}), none, none, none}, 200, "Bicycle"},
	} {
		a.a.DB = testdb.Offline(t, tc.steps...).DB
		requestAsset(t, mux, tc.path, tc.body, tc.status, tc.contains)
	}
	for _, suffix := range []string{"", "&page=1", "&pageSize=2", "&cursor=c", "&order=name", "&startAtIso=x", "&endAtIso=y"} {
		a.a.DB = testdb.Offline(t, none, none, none, none, none).DB
		requestAsset(t, mux, "/explore?type=bad"+suffix, "", 200, "")
	}
}

func TestAssetAvailabilityAccountSelection(t *testing.T) {
	mux, a := assetHandlers(t)
	for _, tc := range []struct {
		identity      *dto.ProfileIdentityDTO
		linked, owner string
	}{
		{nil, "parent", "parent"}, {nil, "", "u"}, {&dto.ProfileIdentityDTO{UserID: "other", AccountUserID: "wrong"}, "", "u"},
		{&dto.ProfileIdentityDTO{UserID: "u"}, "parent", "parent"}, {&dto.ProfileIdentityDTO{UserID: "u", AccountUserID: "id"}, "parent", "id"},
	} {
		a.p.Identity = tc.identity
		a.p.User = bson.M{"accountUserId": tc.linked}
		for _, suffix := range []string{"?page=1", "/stats"} {
			db := testdb.Offline(t, assetReply())
			a.a.DB = db.DB
			requestAsset(t, mux, "/a/availability"+suffix, "", 200, "items")
			if db.Commands[0].Lookup("filter", "ownerUserId").StringValue() != tc.owner {
				t.Fatal(db.Commands)
			}
		}
	}
}

func TestAssetInvalidWrites(t *testing.T) {
	mux, a := assetHandlers(t)
	for _, path := range []string{"/upsert", "/requests", "/make-manager", "/revoke-manager", "/members/action", "/replace", "/leave-ownership", "/restore", "/delete", "/take-over"} {
		requestAsset(t, mux, path, "!", 400, "")
	}
	for _, path := range []string{"/make-manager", "/delete", "/replace"} {
		requestAsset(t, mux, path, "null", 400, "")
	}
	for _, path := range []string{"/make-manager", "/members/action", "/leave-ownership", "/restore", "/delete", "/take-over", "/replace"} {
		requestAsset(t, mux, path, "{}", 403, "")
	}
	requestAsset(t, mux, "/requests?batch=true", "!", 400, "")
	requestAsset(t, mux, "/requests?batch=true", "[]", 400, "")
	requestAsset(t, mux, "/requests", "{}", 200, "")
	requestAsset(t, mux, "/upsert", "{}", 200, "")
	a.a.DB = testdb.Offline(t, assetReply(), testdb.Failure()).DB
	requestAsset(t, mux, "/upsert", `{"userId":"u","asset":{"id":"a","type":"Transport"}}`, 503, "")
}

func TestAssetMutationResponses(t *testing.T) {
	mux, a := assetHandlers(t)
	allow := assetReply(bson.M{"resourceType": "asset", "permission": "manage", "required": bson.A{"actorMatchesSubject"}})
	none := assetReply()
	asset := bson.M{"assetId": "a", "ownerUserId": "u", "title": "Bicycle", "version": int64(0)}
	row := assetReply(asset)
	profiles := assetReply(a.p.User)
	member := bson.M{"userId": "u", "status": "accepted", "id": "r", "booking": bson.M{"eventId": "e", "subEventId": "s"}}
	joined := assetReply(bson.M{"assetId": "a", "ownerUserId": "other", "requests": bson.A{member}})
	const owner = `{"userId":"u","assetId":"a"}`
	const action = `{"actorUserId":"u","assetId":"a","eventId":"e","subEventId":"s","action":`
	for _, tc := range []struct {
		path, body string
		steps      []bson.D
		contains   string
	}{
		{"/make-manager", `{"userId":"u","assetId":"a","targetUserId":"v"}`, []bson.D{row, none, profiles, allow, none, assetReply(bson.M{"userId": "v", "status": "accepted"}), assetReply(bson.M{"userId": "v"})}, "Bicycle"},
		{"/members/action", action + `"join"}`, []bson.D{joined}, "accepted"},
		{"/members/action", action + `"leave"}`, []bson.D{joined, none, none, none, none, allow, none}, "deleted"},
		{"/restore", owner, []bson.D{allow, none, assetReply(bson.M{"assetId": "a", "ownerUserId": "u", "status": "T", "title": "Bicycle"})}, "Bicycle"},
		{"/replace", `{"userId":"u"}`, []bson.D{allow, none, row, none}, ""},
		{"/requests", owner, []bson.D{row, allow, none, none, testdb.Written(1), none, assetReply(bson.M{"category": "asset", "sourceId": "a", "status": "accepted", "version": 1})}, "Bicycle"},
		{"/requests?batch=true", "[{}," + owner + "]", []bson.D{row, allow, none, none, testdb.Written(1), none, assetReply(bson.M{"category": "asset", "sourceId": "a", "status": "accepted", "version": 1})}, "[null,{"},
		{"/requests", owner, []bson.D{row, allow, none, none, testdb.Written(1), none, assetReply(bson.M{"category": "asset", "sourceId": "a", "status": "accepted", "version": 1}), testdb.Written(1), assetReply(bson.M{"assetId": "a", "title": "No owner"})}, "No owner"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			db := testdb.Offline(t)
			a.a.DB = db.DB
			db.Respond = func(cmd string, body bson.M) bson.D {
				if i := len(db.Commands) - 1; i < len(tc.steps) {
					return tc.steps[i]
				}
				switch cmd {
				case "find", "aggregate":
					if body[cmd] == "affinityRecomputeTasks" {
						return assetReply(bson.M{"_id": "job", "version": 1, "pendingCounterTracked": true})
					}
					return none
				case "findAndModify":
					return bson.D{{Key: "ok", Value: 1}, {Key: "value", Value: body["update"].(bson.M)["$setOnInsert"]}}
				case "update", "insert", "delete":
					return testdb.Written(1)
				default:
					t.Fatalf("unexpected %s", cmd)
					return nil
				}
			}
			requestAsset(t, mux, tc.path, tc.body, 200, tc.contains)
			if t.Failed() {
				for _, c := range db.Commands {
					t.Log(c.Index(0))
				}
			}
		})
	}
}
