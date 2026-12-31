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
	platform "github.com/fssrepository/myscoutee-base/server/go/domain/platform/service"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func TestAccountHandlers(t *testing.T) {
	t.Setenv("ADMIN_STATS_ENABLED", "false")
	mux := http.NewServeMux()
	Register(mux, &auth.Auth{})
	RegisterModeration(mux, &auth.Auth{}, redis.Client{})
	fail, w, empty := testdb.Failure(), testdb.Written(1), testdb.Rows("users")
	user := bson.M{"userId": "me", "name": "me"}
	host := bson.M{"userId": "me", "following": bson.M{"organizerIds": bson.A{"host"}}}
	submit := submitModeration(redis.Client{}, func(_ *mongo.Database, _ *http.Request, key string) *string { return new("localized " + key) })
	const settings = `{"userId":"me","gameSettings":{"enabled":false,"newContacts":false,"met":false,"excludeAfterSecondMeeting":false}}`
	const prefs = `{"filterPreferences":{"languages":["en"]}}`
	const page = "/auth/me/page-filter-preferences"
	selected := testdb.Rows("userPageFilterPreferences", bson.M{"filters": bson.M{"followedOnly": true, "followedOrganizerIds": bson.A{"host"}}})
	const feedback = "/auth/me/feedback"
	const report = "/auth/me/report-user"
	for _, tc := range []struct {
		name               string
		fn                 auth.AuthHandler
		method, path, body string
		user               bson.M
		steps              []bson.D
		status             int
		contains           string
	}{
		{"experiences without profile", experiences, "GET", "/", "", nil, nil, 200, `"entries":[]`},
		{"empty experiences without profile", experiences, "POST", "/", "", nil, nil, 200, `"entries":[]`},
		{"filter malformed", saveFilters, "POST", "/", "{", user, nil, 400, ""},
		{"empty user", saveFilters, "POST", "/", `{"gameSettings":{}}`, nil, nil, 400, ""},
		{"missing enabled", saveFilters, "POST", "/", `{"userId":"me","gameSettings":{}}`, user, nil, 400, ""},
		{"missing met", saveFilters, "POST", "/", `{"userId":"me","gameSettings":{"enabled":true,"newContacts":true}}`, user, nil, 400, ""},
		{"missing exclude", saveFilters, "POST", "/", strings.Replace(settings, `,"excludeAfterSecondMeeting":false`, "", 1), user, nil, 400, ""},
		{"settings failed", saveFilters, "POST", "/", settings, user, []bson.D{fail}, 503, ""},
		{"unchanged", saveFilters, "POST", "/", settings, user, []bson.D{{{Key: "ok", Value: 1}, {Key: "n", Value: 1}, {Key: "nModified", Value: 0}}}, 200, ""},
		{"recompute failed", saveFilters, "POST", "/", settings, bson.M{"userId": "me"}, []bson.D{w, fail}, 503, ""},
		{"recompute", saveFilters, "POST", "/", settings, bson.M{"userId": "me"}, []bson.D{w, empty, testdb.Rows("affinityRecomputeTasks", bson.M{"pendingCounterTracked": true}), w}, 200, ""},
		{"preferences failed", saveFilters, "POST", "/", prefs, user, []bson.D{fail}, 503, ""},
		{"preferences saved", saveFilters, "POST", "/", prefs, user, []bson.D{w}, 200, ""},
		{"page malformed", pageFilters, "POST", page, "{", user, nil, 400, ""},
		{"page missing", pageFilters, "POST", page, "{}", user, nil, 400, ""},
		{"page user", pageFilters, "GET", page, "", nil, nil, 401, ""},
		{"page key", pageFilters, "GET", page, "", user, nil, 400, ""},
		{"page failed", pageFilters, "GET", page + "?pageKey=event-explore", "", user, []bson.D{fail}, 503, ""},
		{"page read", pageFilters, "GET", page + "?pageKey=event-explore", "", user, []bson.D{empty}, 200, "{"},
		{"page organizers", pageFilters, "GET", page + "?pageKey=event-explore", "", host, []bson.D{selected, testdb.Rows("users", bson.M{"userId": "host", "name": "Alex"})}, 200, `"followedOrganizers":[{`},
		{"page organizers failed", pageFilters, "GET", page + "?pageKey=event-explore", "", host, []bson.D{selected, fail}, 503, ""},
		{"page save", pageFilters, "POST", page, `{"pageKey":"event-explore","filters":{}}`, user, []bson.D{w}, 200, ""},
		{"contacts", contacts, "GET", "/", "", user, []bson.D{empty}, 200, "[]"},
		{"contact malformed", contacts, "PUT", "/", "{", user, nil, 400, ""},
		{"contacts failed", contacts, "PUT", "/", "{}", user, []bson.D{fail}, 503, ""},
		{"contact delete", contacts, "DELETE", "/", "", user, []bson.D{fail}, 503, ""},
		{"contact missing", contactProfile, "GET", "/", "", user, []bson.D{empty}, 200, "experiences"},
		{"profile failed", contactProfile, "GET", "/", "", user, []bson.D{fail}, 503, ""},
		{"follow user", following, "GET", "/", "", nil, nil, 401, ""},
		{"follow id", following, "GET", "/", "", user, nil, 400, ""},
		{"follow failed", following, "GET", "/?userId=me", "", host, []bson.D{fail}, 503, ""},
		{"follow list", following, "GET", "/?userId=me", "", user, nil, 200, "[]"},
		{"follow malformed", following, "POST", "/", "{", user, nil, 400, ""},
		{"follow empty", following, "POST", "/", "{}", user, nil, 400, ""},
		{"unfollow", following, "POST", "/", `{"organizerId":"host"}`, host, []bson.D{testdb.Rows("users", host), w}, 200, "eventCountDelta"},
		{"realtime malformed", realtime, "POST", "/", "{", user, nil, 400, ""},
		{"realtime missing", realtime, "POST", "/", "{}", nil, nil, 200, ""},
		{"realtime failed", realtime, "POST", "/", "{}", bson.M{"accountUserId": "parent"}, []bson.D{fail}, 503, ""},
		{"feedback malformed", submit, "POST", feedback, "{", user, nil, 400, ""},
		{"feedback nil", submit, "POST", feedback, "null", user, nil, 400, ""},
		{"feedback failed", submit, "POST", feedback, "{}", user, []bson.D{fail}, 503, ""},
		{"feedback saved", submit, "POST", feedback, "{}", user, []bson.D{w}, 200, `"submitted":true`},
		{"report malformed", submit, "POST", report, "{", user, nil, 400, ""},
		{"report nil", submit, "POST", report, "null", user, nil, 400, ""},
		{"report denied", submit, "POST", report, "{}", user, nil, 200, "localized account.report.error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			a := account.Accounts{Config: &config.Runtime{}}
			a.DB = db.DB
			a.Settings = platform.NewSettings(t.Context(), testdb.Offline(t, empty).DB, nil)
			r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			r.SetPathValue("contactId", "id")
			r.SetPathValue("userId", "target")
			out := httptest.NewRecorder()
			tc.fn(out, r, a, &account.Principal{User: tc.user})
			if out.Code != tc.status || len(db.Commands) != len(tc.steps) || !strings.Contains(out.Body.String(), tc.contains) {
				t.Fatal(out.Code, len(db.Commands), out.Body.String())
			}
		})
	}
}

func TestRealtimeSnapshot(t *testing.T) {
	db := testdb.Offline(t)
	db.Respond = func(cmd string, body bson.M) bson.D {
		coll, _ := body[cmd].(string)
		if cmd == "distinct" {
			return bson.D{{Key: "ok", Value: 1}, {Key: "values", Value: bson.A{}}}
		}
		return testdb.Rows(coll)
	}
	a := account.Accounts{Config: &config.Runtime{}}
	a.DB = db.DB
	out := httptest.NewRecorder()
	realtime(out, httptest.NewRequest("POST", "/", strings.NewReader("{}")), a, &account.Principal{User: bson.M{"userId": "me"}})
	if out.Code != 200 || !strings.Contains(out.Body.String(), "cursor") {
		t.Fatal(out.Code, out.Body.String())
	}
}
