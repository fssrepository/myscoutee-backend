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

func TestFeedbackHandlers(t *testing.T) {
	t.Setenv("ADMIN_STATS_ENABLED", "false")
	client := redis.Client{}
	mux := http.NewServeMux()
	Register(mux, &auth.Auth{}, client)
	me := bson.M{"userId": "me"}
	distinct := func(ids ...string) bson.D {
		return bson.D{{Key: "ok", Value: 1}, {Key: "values", Value: append([]string{}, ids...)}}
	}
	hidden := distinct("blocked")
	empty, answers, events := testdb.Rows("feedbackStates"), testdb.Rows("feedbackAnswers"), testdb.Rows("events")
	w, fail := testdb.Written(1), testdb.Failure()
	event := testdb.Rows("events", bson.M{"sourceId": "e", "creatorUserId": "host", "acceptedMemberUserIds": bson.A{"me"}, "endAtIso": "2024-01-01T10:00:00Z"})
	member := testdb.Rows("activityMembers", bson.M{"status": "accepted"})
	allowed := []bson.D{member, event, testdb.Rows("accessPolicyDefinitions", bson.M{"resourceType": "event", "permission": "participate", "required": bson.A{"acceptedParticipation"}}), testdb.Rows("accessGrants")}
	profiles := testdb.Rows("users", bson.M{"userId": "host"})
	submitted := append(allowed, event, profiles, testdb.Rows("feedbackStates", bson.M{"submittedAtIso": "old"}), w, w, events, answers, w, profiles, testdb.Rows("affinityConfigs"), testdb.Rows("affinityRecomputeTasks", bson.M{"pendingCounterTracked": true}), w, event, profiles, empty, answers)
	space := testdb.Rows("communityGroups", bson.M{"policy": bson.M{"workspace": true}})
	workspace := func(steps ...bson.D) []bson.D {
		return append([]bson.D{space, member, testdb.Rows("users", me)}, steps...)
	}
	send := submit(client)
	const id = `{"eventId":"e"}`
	const body = `{"feedback":{"eventId":"e","cards":[{"id":"feedback-event-e","kind":"event","targetUserId":"host","answerPrimary":"good"}]}}`
	const stats = "/evaluations/stats/provider?userId=me"
	const list = "?userId=me"
	for _, tc := range []struct {
		name, path, body string
		fn               auth.AuthHandler
		user             bson.M
		code             int
		steps            []bson.D
	}{
		{"no query", "", "", states, me, 400, nil},
		{"absent actor", list, "", states, nil, 401, nil},
		{"blocks", list, "", states, me, 503, []bson.D{fail}},
		{"answers", list, "", states, me, 503, []bson.D{hidden, fail}},
		{"states", list, "", states, me, 200, []bson.D{hidden, answers, empty}},
		{"received", "/received" + list, "", states, me, 200, []bson.D{hidden, events}},
		{"malformed change", "/remove", "{", change, me, 400, nil},
		{"anonymous change", "/restore", id, change, nil, 401, nil},
		{"other account", "/note", `{"userId":"other"}`, change, me, 403, nil},
		{"note", "/note", `{"eventId":"e","text":" note "}`, change, me, 200, append(allowed, empty, w)},
		{"missing event", "/remove", `{"userId":"me"}`, change, me, 403, nil},
		{"invalid detail", "/detail", "{", detail, me, 400, nil},
		{"event query", "/detail", id, detail, me, 503, []bson.D{fail}},
		{"detail", "/detail", id, detail, me, 200, []bson.D{events}},
		{"stat", "/stat", id, detail, me, 200, []bson.D{events}},
		{"invalid submit", "/submit", "{", send, me, 400, nil},
		{"invalid answer", "/submit", "{}", send, me, 400, nil},
		{"submit", "/submit", body, send, me, 200, submitted},
		{"invalid command", "/evaluations/e", "{", evaluation, me, 400, nil},
		{"missing caller", "/evaluations/stats/provider", "", evaluation, me, 400, nil},
		{"no account", stats, "", evaluation, nil, 401, nil},
		{"hidden profiles", stats, "", evaluation, me, 503, workspace(fail)},
		{"hidden accounts", stats, "", evaluation, me, 503, workspace(hidden, fail)},
		{"unknown evaluation", "/evaluations/e", `{"action":"remove"}`, evaluation, me, 404, workspace(distinct(), testdb.Rows("feedbackEvaluations"))},
		{"hidden provider", stats, "", evaluation, me, 404, workspace(hidden, distinct("provider"))},
		{"stats query", stats, "", evaluation, me, 503, workspace(distinct(), fail)},
		{"aggregate", stats, "", evaluation, me, 200, workspace(distinct(), testdb.Rows("feedbackEvaluations"))},
		{"invalid page", "/page", "{", page, me, 400, nil},
		{"events failure", "/page", "{}", page, me, 503, []bson.D{fail}},
		{"page", "/page", "{}", page, me, 200, []bson.D{events, events, distinct(), answers, empty}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			method := "GET"
			if tc.body != "" {
				method = "POST"
			}
			req := httptest.NewRequest(method, "/feedback"+tc.path, strings.NewReader(tc.body))
			if _, pattern := mux.Handler(req); pattern == "" {
				t.Fatal("route missing")
			}
			req.SetPathValue("provider", "provider")
			req.SetPathValue("id", "e")
			res := httptest.NewRecorder()
			tc.fn(res, req, account.Accounts{Sessions: account.Sessions{DB: db.DB}, Config: &config.Runtime{}}, &account.Principal{User: tc.user})
			if res.Code != tc.code || len(db.Commands) != len(tc.steps) || res.Code == 200 && tc.name != "note" && !json.Valid(res.Body.Bytes()) {
				t.Fatal(res.Code, res.Body.String(), len(db.Commands))
			}
			if tc.name == "note" && db.Commands[5].Lookup("documents", "0", "organizerNote").StringValue() != "note" {
				t.Fatal(db.Commands)
			}
			if tc.name == "aggregate" && db.Commands[4].Lookup("pipeline", "0", "$match", "providerAccountId").StringValue() != "provider" {
				t.Fatal(db.Commands)
			}
		})
	}
}
