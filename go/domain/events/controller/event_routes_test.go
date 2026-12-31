package controller

import (
	"context"
	"encoding/json"
	jobs "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/service"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
	payments "github.com/fssrepository/myscoutee-backend/go/domain/payments/service"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"github.com/fssrepository/myscoutee-base/server/go/common/redis"
	auth "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/controller"
	account "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
	chat "github.com/fssrepository/myscoutee-base/server/go/domain/chat/controller"
	"github.com/fssrepository/myscoutee-base/server/go/domain/platform/config"
	"go.mongodb.org/mongo-driver/v2/bson"
)

type eventAccess struct {
	a    account.Accounts
	user bson.M
}

func (a eventAccess) Require(next auth.AuthHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { next(w, r, a.a, &account.Principal{User: a.user}) }
}
func eventAccessFor(db *testdb.Mock) eventAccess {
	var a account.Accounts
	a.DB = db.DB
	a.Demo = true
	a.Config = &config.Runtime{}
	a.Notifications.Workspaces = func(context.Context, *mongo.Database, []string) (map[string]jobs.Workspace, error) {
		return map[string]jobs.Workspace{}, nil
	}
	return eventAccess{a, bson.M{"userId": "u"}}
}
func (a eventAccess) request(method, url, body string) *httptest.ResponseRecorder {
	mux := http.NewServeMux()
	RegisterEvents(mux, a, redis.Client{}, chat.ChatState{}, payments.LocalPayments{})
	RegisterMembers(mux, a, redis.Client{}, chat.ChatState{}, payments.LocalPayments{})
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(method, "/activities/events"+url, strings.NewReader(body)))
	return w
}
func rows(items ...bson.M) bson.D { return testdb.Rows("events", items...) }
func allowed(tail ...bson.D) []bson.D {
	return append([]bson.D{rows(), rows(bson.M{"creatorUserId": "u"}), rows(bson.M{"resourceType": "event", "permission": "manage", "required": bson.A{"actorCanManageEvent"}}), rows()}, tail...)
}

type routeCase struct {
	url, body string
	status    int
	steps     []bson.D
}

func checkRoutes(t *testing.T, cases ...routeCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.url, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			method := "GET"
			if tc.body != "" {
				method = "POST"
			}
			w := eventAccessFor(db).request(method, tc.url, tc.body)
			if w.Code != tc.status || len(db.Commands) != len(tc.steps) {
				t.Errorf("status %d want %d, commands %d want %d, response %.110s", w.Code, tc.status, len(db.Commands), len(tc.steps), w.Body.String())
			}
		})
	}
}
func TestTournamentRoutes(t *testing.T) {
	none, bad := rows(), []bson.D{testdb.Failure()}
	empty := []bson.D{none, none}
	const group = "/tournament-groups"
	const stage = group + "/stage-groups"
	const board = "/leaderboard"
	checkRoutes(t,
		routeCase{board, "", 400, nil}, routeCase{board + "?eventId=e", "", 400, nil}, routeCase{board + "?eventId=e&subEventId=s", "", 503, bad}, routeCase{board + "?eventId=e&subEventId=s", "", 200, empty},
		routeCase{board + "/entry", "{", 400, nil}, routeCase{board + "/entry", "{}", 403, nil}, routeCase{board + "/entry", `{"eventId":"e","actorUserId":"u"}`, 200, allowed()},
		routeCase{group, "", 400, nil}, routeCase{group + "?eventId=e", "", 400, nil}, routeCase{stage + "?eventId=e", "", 400, nil},
		routeCase{group + "?eventId=e&userId=u", "", 503, bad}, routeCase{stage + "?eventId=e&stageId=s", "", 200, empty},
		routeCase{group + "/group", "{", 400, nil}, routeCase{group + "/group/delete", "{", 400, nil}, routeCase{group + "/group/delete", `{"eventId":"e"}`, 503, bad}, routeCase{group + "/group", `{"eventId":"e"}`, 200, empty},
	)
}
func TestTournamentStageSnapshot(t *testing.T) {
	const url = "/tournament-groups/stage-groups?eventId=e&stageId=s&userId=u&view=snapshot"
	none, fail := rows(), testdb.Failure()
	checkRoutes(t, routeCase{url, "", 503, []bson.D{fail}})
	for _, slot := range []string{"", "e:slot:1"} {
		steps := []bson.D{none, none}
		owner := "e"
		if slot != "" {
			owner = slot
			steps = append(steps, none, none)
		}
		for _, available := range []bool{false, true} {
			reads := append(steps, fail)
			if available {
				reads = append(steps, none, none)
			}
			db := testdb.Offline(t, reads...)
			w := eventAccessFor(db).request("GET", url+"&slotId="+slot, "")
			var result dto.EventTournamentStageSnapshot
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Groups == nil || (result.Leaderboard != nil) != available || len(db.Commands) != len(reads) {
				t.Fatal(w.Code, w.Body.String(), db.Commands)
			}
			if available && (result.Leaderboard.EventID != owner || result.Leaderboard.SubEventID != "s") {
				t.Fatal(result.Leaderboard)
			}
		}
	}
}

func TestMingleAndCalendarRoutes(t *testing.T) {
	none, fail := rows(), testdb.Failure()
	const state = "/mingle/state"
	const calendar = "/calendar/export"
	checkRoutes(t, routeCase{state, "", 400, nil}, routeCase{state + "?userId=u&roundNumber=x", "", 400, nil}, routeCase{state + "?userId=u&roundNumber=1", "", 200, []bson.D{none}},
		routeCase{state + "?userId=u", "", 503, []bson.D{fail}}, routeCase{"/mingle/action", "{", 400, nil}, routeCase{"/mingle/action", `{"eventId":"e"}`, 404, []bson.D{none}},
		routeCase{calendar, "", 503, []bson.D{fail}}, routeCase{calendar, "", 204, []bson.D{none, none}})
	w := httptest.NewRecorder()
	mingleResponse(w, &dto.MingleState{}, nil)
	if w.Code != 200 || w.Body.Len() == 0 {
		t.Fatal(w)
	}
	for _, id := range []string{"", "anonymousUser"} {
		a := eventAccessFor(testdb.Offline(t))
		a.user["userId"] = id
		if w := a.request("GET", calendar, ""); w.Code != 401 {
			t.Fatal(w)
		}
	}
}
func TestInviteCandidateRoutes(t *testing.T) {
	const invite = "/invite-candidates"
	bad := []bson.D{testdb.Failure()}
	checkRoutes(t, routeCase{invite, "{", 400, nil}, routeCase{invite, "{}", 200, nil}, routeCase{invite, `{"purpose":"payment"}`, 200, nil},
		routeCase{invite, `{"ownerType":"event","ownerId":"e"}`, 503, bad}, routeCase{invite, `{"ownerType":"asset","ownerId":"other"}`, 503, bad}, routeCase{invite, `{"ownerType":"community","ownerId":"c"}`, 503, bad},
		routeCase{invite, `{"ownerType":"community","ownerId":"c"}`, 503, []bson.D{rows(bson.M{}), rows(bson.M{"status": "accepted", "role": "Admin"}), testdb.Failure()}})
	for _, tc := range []struct {
		steps  []bson.D
		status int
	}{{[]bson.D{rows()}, 401}, {[]bson.D{rows(bson.M{"userId": "a"}), testdb.Failure()}, 503}} {
		db := testdb.Offline(t, tc.steps...)
		a := eventAccessFor(db)
		a.user["accountUserId"] = "a"
		if w := a.request("POST", invite, `{"ownerType":"asset","ownerId":"a"}`); w.Code != tc.status {
			t.Error(w.Code, tc.status)
		}
	}
}

func TestEventResourceRoutes(t *testing.T) {
	const base = "/subevent-resources"
	const sub = "?ownerId=e&subEventId=s"
	const own = sub + "&assetOwnerUserId=u"
	const scope = base + "/scope"
	const contributions = base + "/contributions"
	const read = base + "/read"
	const remove = base + "/remove-assignment"
	const replace = base + "/replace"
	const assignment = `{"ownerId":"e","subEventId":"main-event:e","assetId":"car","assetOwnerUserId":"u"}`
	none, fail := rows(), testdb.Failure()
	member := rows(bson.M{"status": "accepted"})
	checkRoutes(t,
		routeCase{base, "", 400, nil}, routeCase{base + "?ownerId=e", "", 400, nil}, routeCase{base + sub, "", 400, nil}, routeCase{base + own, "", 503, []bson.D{fail}}, routeCase{base + own, "", 200, []bson.D{none}},
		routeCase{base + own, "", 200, append([]bson.D{rows(bson.M{"assetOwnerUserId": "u"})}, allowed()...)},
		routeCase{scope, "", 400, nil}, routeCase{scope + "?ownerId=e", "", 400, nil}, routeCase{scope + sub, "", 400, nil}, routeCase{scope + sub + "&viewerUserId=u", "", 503, []bson.D{fail}}, routeCase{scope + sub + "&viewerUserId=u", "", 200, allowed(none)},
		routeCase{contributions, "", 400, nil}, routeCase{contributions + "?ownerId=e", "", 400, nil}, routeCase{contributions + sub, "", 400, nil}, routeCase{contributions + own, "", 400, nil},
		routeCase{contributions + own + "&assetId=a&page=x", "", 400, nil}, routeCase{contributions + own + "&assetId=a&pageSize=4", "", 503, []bson.D{fail}}, routeCase{contributions + own + "&assetId=", "", 200, nil},
		routeCase{read, "{", 400, nil}, routeCase{read, "{}", 400, nil}, routeCase{read, `{"ownerId":"e:s:g","subEventId":"s","resourceType":"Supplies"}`, 200, allowed(member, member, testdb.Written(1))},
		routeCase{remove, "{", 400, nil}, routeCase{remove, "{}", 200, nil}, routeCase{remove, assignment, 503, []bson.D{fail}},
		routeCase{replace, "{", 400, nil}, routeCase{replace, "{}", 200, nil}, routeCase{replace, assignment, 503, []bson.D{fail}},
	)
}

// Route fixtures reply to each command in memory. An omitted collection has no rows.
type routeData map[string][]bson.M

func (data routeData) fixture(t *testing.T, failAt int) *testdb.Mock {
	t.Helper()
	t.Setenv("ADMIN_STATS_ENABLED", "false")
	db := testdb.Offline(t)
	db.Respond = func(name string, body bson.M) bson.D {
		if len(db.Commands) == failAt {
			return testdb.Failure()
		}
		coll, _ := body[name].(string)
		switch name {
		case "find", "aggregate":
			return testdb.Rows(coll, data[coll]...)
		case "distinct":
			if coll == "events" || coll == "activityMembers" {
				if room := data["tournamentRooms"]; len(room) > 0 {
					return bson.D{{Key: "ok", Value: 1}, {Key: "values", Value: bson.A{room[0]["sourceId"]}}}
				}
			}
			return bson.D{{Key: "ok", Value: 1}, {Key: "values", Value: bson.A{}}}
		case "count":
			return testdb.Written(len(data[coll]))
		case "update":
			return testdb.Written(len(body["updates"].(bson.A)))
		case "insert", "delete":
			return testdb.Written(1)
		case "findAndModify":
			var value any
			if len(data[coll]) > 0 {
				value = data[coll][0]
			}
			return bson.D{{Key: "ok", Value: 1}, {Key: "value", Value: value}}
		default:
			t.Fatalf("unexpected %s", name)
			return nil
		}
	}
	return db
}
func operations(db *testdb.Mock) string {
	var ops []string
	for _, cmd := range db.Commands {
		op := cmd.Index(0)
		ops = append(ops, op.Key()+"."+op.Value().String())
	}
	return strings.Join(ops, " ")
}
func eventData() routeData {
	return routeData{
		"events":                  {{"_id": "id", "sourceId": "e", "creatorUserId": "u", "ownerUserId": "u", "status": "A", "capacityMax": 1, "title": "Test", "startAtIso": "2099-01-01T10:00:00Z", "endAtIso": "2099-01-01T11:00:00Z"}},
		"accessPolicyDefinitions": {{"resourceType": "event", "permission": "manage"}},
	}
}
func TestResourceAndCalendarResults(t *testing.T) {
	for _, op := range []string{"remove-assignment", "replace", "calendar"} {
		t.Run(op, func(t *testing.T) {
			data := eventData()
			if op == "remove-assignment" {
				data["activityResources"] = []bson.M{{"_id": "r", "ownerId": "e", "subEventId": "main-event:e", "assetOwnerUserId": "u", "assetAssignmentIds": bson.M{"Transport": bson.A{"car"}}, "assetSettingsByType": bson.M{"Transport": bson.M{"car": bson.M{"addedByUserId": "u", "capacityMax": 2}}}}}
			}
			db := data.fixture(t, 0)
			a := eventAccessFor(db)
			var w *httptest.ResponseRecorder
			if op == "calendar" {
				w = a.request("GET", "/calendar/export", "")
				if !strings.Contains(w.Body.String(), "BEGIN:VEVENT") || w.Header().Get("Content-Type") != "text/calendar;charset=UTF-8" {
					t.Fatal(w.Code, operations(db))
				}
			} else {
				w = a.request("POST", "/subevent-resources/"+op, `{"ownerId":"e","subEventId":"main-event:e","assetId":"car","assetOwnerUserId":"u"}`)
			}
			if w.Code != 200 || w.Body.Len() == 0 {
				t.Fatal(w.Code, operations(db))
			}
		})
	}
}

func adminData() routeData {
	data := eventData()
	data["activityMembers"] = []bson.M{{"_id": "m", "ownerType": "event", "ownerId": "e", "userId": "u", "role": "Admin", "status": "accepted"}}
	return data
}

// A zero in failures replays the request with each command failing in turn.
func (data routeData) verify(t *testing.T, method, url, body string, status int, failures ...int) {
	t.Helper()
	run := func(at, want int) int {
		db := data.fixture(t, at)
		w := eventAccessFor(db).request(method, url, body)
		// Only the pending-count metric is best effort after the outbox write.
		if at > 0 && at <= len(db.Commands) && db.Commands[at-1].Lookup("aggregate").String() == `"notificationOutbox"` {
			want = status
		}
		if w.Code != want || at > 0 && len(db.Commands) < at {
			t.Errorf("%s fail at %d, status %d want %d, %.100s, %s", url, at, w.Code, want, w.Body.String(), operations(db))
		}
		return len(db.Commands)
	}
	n := run(0, status)
	for _, at := range failures {
		if at == 0 {
			for i := 1; i <= n; i++ {
				run(i, 503)
			}
		} else {
			run(at, 503)
		}
	}
}

func TestEventRequests(t *testing.T) {
	for _, url := range []string{"/sync", "/explore", "/filter", "/stage-action", "/sub-events", "/take-over", "/publish", "/unpublish", "/restore", "/cancel", "/trash", "/checkout/slots", "/watch"} {
		checkRoutes(t, routeCase{url, "{", 400, nil})
	}
	const action = `{"sourceId":"e"}`
	none, fail := rows(), testdb.Failure()
	checkRoutes(t,
		routeCase{"/sync", "null", 200, nil}, routeCase{"/sync", "{}", 200, nil}, routeCase{"/sync", `{"id":"e"}`, 503, []bson.D{fail}},
		routeCase{"", "", 400, nil}, routeCase{"?userId=u&limit=x", "", 400, nil}, routeCase{"/watch", "{}", 400, nil},
		routeCase{"/unwatch", action, 503, []bson.D{testdb.Written(0), fail}}, routeCase{"/unwatch", action, 200, []bson.D{testdb.Written(0), none}},
		routeCase{"/watch", action, 503, []bson.D{rows(bson.M{"sourceId": "e", "creatorUserId": "u"}), testdb.Written(1), fail}},
		routeCase{"/checkout/slots", "{}", 200, nil}, routeCase{"/detail", "", 400, nil}, routeCase{"/detail?userId=u", "", 400, nil},
		routeCase{"/stage-action", "{}", 200, nil}, routeCase{"/stage-action", `{"sourceId":"e","action":"close-stage"}`, 503, []bson.D{fail}},
	)
	for _, url := range []string{"/detail", "/invitation-context", "/publish", "/restore", "/take-over", "/trash"} {
		body, status := action, 403
		if url == "/detail" || url == "/invitation-context" {
			body = ""
			status = 404
			if url == "/invitation-context" {
				status = 200
			}
			url += "?userId=u&eventId=e"
		}
		if url == "/restore" || url == "/trash" {
			status = 200
		}
		checkRoutes(t, routeCase{url, body, 503, []bson.D{fail}}, routeCase{url, body, status, []bson.D{none}})
	}
}

func TestEventResponses(t *testing.T) {
	for _, tc := range []struct{ url, body string }{
		{"?userId=u&limit=2", ""}, {"/explore", "{}"}, {"/filter", "{}"}, {"/detail?userId=u&eventId=e", ""}, {"/invitation-context?userId=u&eventId=e", ""},
		{"/checkout/slots", `{"eventId":"e"}`}, {"/sub-events", `{"eventId":"e","userId":"u"}`}, {"/watch", `{"sourceId":"e"}`},
		{"/take-over", `{"sourceId":"e"}`}, {"/publish", `{"sourceId":"e"}`}, {"/unpublish", `{"sourceId":"e"}`}, {"/restore", `{"sourceId":"e"}`}, {"/trash", `{"sourceId":"e"}`}, {"/cancel", `{"sourceId":"e"}`},
		{"/sync", `{"id":"e"}`}, {"/sync", `{"id":"e","capacityMax":5}`},
	} {
		t.Run(tc.url, func(t *testing.T) {
			data := adminData()
			if tc.url == "/checkout/slots" {
				data["events"][0]["upcomingSlots"] = bson.A{bson.M{"id": "s", "startAtIso": "2099-01-01T10:00:00Z"}}
			}
			m := "POST"
			if tc.body == "" {
				m = "GET"
			}
			if tc.url == "/take-over" {
				data.verify(t, m, tc.url, tc.body, 409)
				return
			}
			data.verify(t, m, tc.url, tc.body, 200, 0)
		})
	}
}

func TestEventStage(t *testing.T) {
	for _, tc := range []struct{ action, from string }{{"finalize-stage", "A"}, {"finalize-stage", "SR"}, {"start-tournament", "E"}, {"resume-tournament", "S"}} {
		t.Run(tc.action, func(t *testing.T) {
			data := adminData()
			data["events"][0]["subEvents"] = bson.A{bson.M{"id": "s", "stageStatus": tc.from}}
			data.verify(t, "POST", "/stage-action", `{"sourceId":"e","subEventId":"s","action":"`+tc.action+`"}`, 200, 0)
		})
	}
}
func TestEventEdits(t *testing.T) {
	for _, name := range []string{"repair", "draft", "publish", "generated", "withdraw", "member", "cancel", "sync changed", "ticket"} {
		t.Run(name, func(t *testing.T) {
			url, body := "/sync", `{"id":"e","capacityMax":5}`
			data := adminData()
			event := data["events"][0]
			switch name {
			case "repair":
				delete(data, "activityMembers")
			case "draft":
				event["status"] = "DR"
				body = `{"id":"e","status":"DR","title":"new"}`
			case "sync changed":
				event["status"] = "DR"
				event["subEventDefinitions"] = bson.A{bson.M{"id": "s"}}
				body = `{"id":"e","title":"new"}`
			case "ticket":
				body = `{"id":"e","ticketing":true}`
				data["activityMembers"] = append(data["activityMembers"], bson.M{"userId": "v", "role": "Member", "status": "accepted", "ownerId": "e"})
			case "publish", "generated":
				event["status"] = "DR"
				event["generated"] = name == "generated"
				url = "/publish"
				body = `{"sourceId":"e"}`
			case "withdraw", "member", "cancel":
				data["users"] = []bson.M{{"userId": "u"}}
				event["creatorUserId"] = "v"
				event["ownerUserId"] = "v"
				data["activityMembers"][0]["role"] = "Member"
				url = "/trash"
				if name == "cancel" {
					url = "/cancel"
				}
				if name == "withdraw" {
					delete(data, "activityMembers")
				}
				body = `{"sourceId":"e","removeMembershipOnly":true,"checkoutState":"deleted"}`
			}
			if name == "cancel" {
				data.verify(t, "POST", url, body, 409, 4)
				return
			}
			if name == "ticket" {
				data.verify(t, "POST", url, body, 503, 39)
				return
			}
			data.verify(t, "POST", url, body, 200, 0)
		})
	}
}

func TestEventInvalidSync(t *testing.T) {
	data := adminData()
	data.verify(t, "POST", "/sync", `{"id":"e","capacityMax":5,"paymentSessionId":"x"}`, 403, 8)
	data["events"][0]["pricing"] = "invalid"
	data.verify(t, "POST", "/sync", `{"id":"e"}`, 503)
	data = adminData()
	delete(data, "accessPolicyDefinitions")
	data.verify(t, "GET", "/invitation-context?userId=u&eventId=e", "", 200)
	data.verify(t, "POST", "/sub-events", "{}", 200)
	data = adminData()
	data["events"][0]["subEvents"] = bson.A{bson.M{"id": "s", "stageStatus": "A"}}
	data.verify(t, "POST", "/stage-action", `{"sourceId":"e","subEventId":"s","action":"suspend-tournament"}`, 200)
}
