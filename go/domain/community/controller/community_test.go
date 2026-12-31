package controller

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/community/service"
	groups "github.com/fssrepository/myscoutee-backend/go/domain/groups/api"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	auth "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/controller"
	account "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
	chat "github.com/fssrepository/myscoutee-base/server/go/domain/chat/controller"
	"github.com/fssrepository/myscoutee-base/server/go/domain/platform/config"
	"go.mongodb.org/mongo-driver/v2/bson"
)

type communitySession struct {
	accounts  account.Accounts
	principal account.Principal
	operator  bool
}

func (s *communitySession) Require(next auth.AuthHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { next(w, r, s.accounts, &s.principal) }
}
func (s *communitySession) RequireOperator(next auth.AuthHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { s.operator = true; next(w, r, s.accounts, &s.principal) }
}

func rows(items ...bson.M) bson.D { return testdb.Rows("communityGroups", items...) }
func request(t *testing.T, path, body string, want int, replies ...bson.D) *testdb.Mock {
	t.Helper()
	op := strings.HasPrefix(path, "/operator/")
	db := testdb.Offline(t)
	var steps []bson.D
	if !op {
		steps = []bson.D{rows(bson.M{"groupType": "community", "policy": bson.M{"workspace": true}}), rows(bson.M{"role": "Member"}), rows(bson.M{"userId": "p", "accountUserId": "u"})}
	}
	steps = append(steps, replies...)
	db.Respond = func(cmd string, body bson.M) bson.D {
		if i := len(db.Commands) - 1; i < len(steps) {
			return steps[i]
		}
		switch cmd {
		case "find", "aggregate":
			return testdb.Rows(body[cmd].(string))
		case "insert", "update", "delete":
			return testdb.Written(1)
		}
		t.Fatalf("unexpected %s on %s", cmd, path)
		return nil
	}
	session := &communitySession{}
	session.accounts.DB = db.DB
	session.accounts.Config = &config.Runtime{}
	session.principal.User = bson.M{"userId": "p", "accountUserId": "u"}
	if want == 401 {
		session.principal.User = nil
	}
	mux := http.NewServeMux()
	Register(mux, session, chat.ChatState{})
	method := "GET"
	if body != "" {
		method = "POST"
	}
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != want || op != session.operator || want == 200 && w.Body.Len() == 0 && !strings.HasSuffix(path, "/cancel") {
		t.Fatalf("%s %s: got %d %q, want %d after %d commands", method, path, w.Code, w.Body.String(), want, len(db.Commands))
	}
	return db
}

const (
	casesPath         = "/community-cases"
	tasksPath         = casesPath + "/tasks"
	offerPath         = "/service-offerings"
	announcementsPath = "/community-announcements"
	calendarPath      = offerPath + "/calendar"
	appointmentsPath  = casesPath + "/c/appointments"
	cancelPath        = appointmentsPath + "/book/cancel"
	userQuery         = "?userId=p"
	bookingQuery      = userQuery + "&serviceId=s&providerAccountId=v"
	calendarQuery     = userQuery + "&rangeStart=2026-01-01&rangeEnd=2026-01-02"
)

func TestCommunityRequestValidation(t *testing.T) {
	for _, path := range []string{casesPath, offerPath, announcementsPath, calendarPath, appointmentsPath} {
		request(t, path, "", 400)
	}
	for _, path := range []string{casesPath + userQuery, offerPath + userQuery, announcementsPath + userQuery, calendarPath + calendarQuery, appointmentsPath + bookingQuery} {
		request(t, path, "", 401)
	}
	for _, path := range []string{casesPath, casesPath + "/c/action", tasksPath, offerPath, announcementsPath, appointmentsPath} {
		request(t, path, "{}", 401)
	}
	for _, path := range []string{casesPath, casesPath + "/c/action", casesPath + "/c/read", tasksPath, tasksPath + "/t/action", offerPath, offerPath + "/s/action", announcementsPath, announcementsPath + "/v/action", appointmentsPath, cancelPath} {
		request(t, path, "{", 400)
	}
	request(t, casesPath+"/c/read", "null", 400)
	request(t, cancelPath, "{}", 400)
	for _, path := range []string{
		casesPath + userQuery + "&pageSize=x", casesPath + userQuery + "&rangeStart=bad&rangeEnd=bad", tasksPath + userQuery + "&status=bad",
		offerPath + userQuery + "&pageSize=x", offerPath + userQuery + "&maxDistanceKm=x", offerPath + userQuery + "&scope=other",
		announcementsPath + userQuery, announcementsPath + userQuery + "&communityId=g&pageSize=x", announcementsPath + userQuery + "&communityId=g&voting=bad",
		appointmentsPath + userQuery, appointmentsPath + userQuery + "&serviceId=s", appointmentsPath + bookingQuery + "&limit=bad",
		calendarPath + userQuery, calendarPath + userQuery + "&rangeStart=x", calendarPath + userQuery + "&rangeStart=x&rangeEnd=y",
	} {
		request(t, path, "", 400)
	}
}

func exampleCase() bson.M {
	return bson.M{"_id": "c", "baseGroupId": groups.BaseIDs[1], "ownerAccountId": "u", "participantAccountIds": bson.A{"u"}, "status": "open", "caseType": "fault", "version": int64(1)}
}

func TestCommunityCases(t *testing.T) {
	row := rows(exampleCase())
	fail := testdb.Failure()
	request(t, "/operator/community/providers", "", 503, fail)
	request(t, "/operator/community/providers", "", 200)
	request(t, casesPath+userQuery+"&pageSize=2", "", 200)
	request(t, casesPath+"/c"+userQuery, "", 404)
	read := request(t, casesPath+"/c/read", "{}", 200, row, testdb.Written(1), row)
	if read.Commands[4].Lookup("updates", "0", "u", "$inc", "version").AsInt64() != 0 || read.Commands[4].Lookup("updates", "0", "u", "$pull", "attentionAccountIds").StringValue() != "u" {
		t.Fatal(read.Commands[4])
	}
	request(t, casesPath, "{}", 400)
	request(t, casesPath+"/c/action", "{}", 404)
	request(t, casesPath+"/c/action", `{"action":"join"}`, 200, row)
	request(t, casesPath+"/c/action", `{"action":"join"}`, 503, row, fail)
	request(t, casesPath, `{"communityId":"g","title":"Issue","description":"Details","caseType":"fault","audienceAll":true}`, 200, rows(bson.M{"_id": "g"}), rows(bson.M{"userId": "u", "role": "Admin"}))
	request(t, tasksPath+userQuery, "", 200)
	request(t, tasksPath+userQuery+"&status=paused", "", 200)
	request(t, tasksPath+"/t/action", `{"action":"pause"}`, 404)
	request(t, tasksPath, `{"title":"Issue","description":"Note","caseType":"fault","frequency":"once","startAtIso":"2099-01-01T10:00:00Z"}`, 200)
}

func TestOfferingsAndAnnouncements(t *testing.T) {
	viewer := rows(bson.M{"userId": "p", "accountUserId": "u"})
	offer := rows(bson.M{"_id": "s", "ownerAccountId": "u", "status": "draft", "version": int64(1)})
	request(t, offerPath+userQuery, "", 404)
	db := request(t, offerPath+userQuery+"&scope=discover&status=published&pageSize=4&maxDistanceKm=8&serviceIds=a,%20b", "", 200, rows(), viewer)
	if db.Commands[3].Lookup("filter", "_id", "$in", "1").StringValue() != "b" {
		t.Fatal(db.Commands)
	}
	request(t, offerPath+userQuery+"&serviceIds=a&serviceIds=b", "", 200, rows(), viewer)
	request(t, offerPath+"/s"+userQuery, "", 404)
	clear := bson.D{{Key: "ok", Value: 1}, {Key: "values", Value: bson.A{}}}
	request(t, offerPath+"/s"+userQuery, "", 200, offer, viewer, clear, rows())
	request(t, offerPath+"/s"+userQuery+"&feedback=true", "", 200, offer, viewer, clear, rows())
	request(t, offerPath+"/s"+userQuery+"&feedback=true", "", 404)
	request(t, offerPath+"/s"+userQuery+"&feedback=true&cursor=-1", "", 400)
	request(t, offerPath, "{}", 400)
	request(t, offerPath+"/s/action", `{"action":"publish"}`, 200, offer, viewer)
	group, admin := rows(bson.M{"_id": "g"}), rows(bson.M{"userId": "u", "role": "Admin"})
	request(t, announcementsPath+"/v"+userQuery, "", 404)
	request(t, announcementsPath+userQuery+"&communityId=g&pageSize=1&voting=yes", "", 200, group, admin)
	request(t, announcementsPath, "{}", 404)
	request(t, announcementsPath+"/v/action", `{"action":"close"}`, 200, rows(bson.M{"_id": "v", "communityId": "g", "status": "published", "voting": true, "closedAtIso": "date", "closureNotifiedAtIso": "date"}), group, admin)
}

func TestCommunityAppointments(t *testing.T) {
	request(t, calendarPath+calendarQuery, "", 200)
	row := exampleCase()
	row["support"] = bson.A{bson.M{"accountId": "v", "serviceId": "s", "status": "accepted"}}
	item, offer := rows(row), rows(bson.M{"_id": "s", "ownerAccountId": "u", "baseGroupId": groups.BaseIDs[1]})
	request(t, appointmentsPath+bookingQuery, "", 404)
	request(t, appointmentsPath+bookingQuery+"&rangeStart=2026-01-01&rangeEnd=2026-01-31&limit=2", "", 200, item, offer)
	request(t, appointmentsPath, "{}", 400)
	request(t, appointmentsPath, `{"serviceId":"s","providerAccountId":"v","operationId":"op","slotIds":[]}`, 200, item, offer)
	cal := rows(bson.M{"appointments": bson.A{bson.M{"_id": "book", "caseId": "c", "status": "cancelled"}}})
	request(t, cancelPath, `{"providerAccountId":"v"}`, 503, item, cal, testdb.Failure())
	request(t, cancelPath, `{"providerAccountId":"v"}`, 200, item, cal)
}

func TestPublishCase(t *testing.T) {
	fail, none := testdb.Failure(), rows()
	scheduled := bson.D{{Key: "ok", Value: 1}, {Key: "value", Value: bson.M{"pendingCounterTracked": true, "status": "scheduled"}}}
	for _, tc := range []struct {
		name, action string
		steps        []bson.D
		want         bool
	}{
		{"snapshot", "complete", nil, false}, {"schedule", "complete", []bson.D{fail}, false},
		{"feedback", "complete", []bson.D{scheduled, none, none, none}, true},
		{"notify", "updated", []bson.D{none, none, fail}, false}, {"chat", "updated", []bson.D{fail}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			a := account.Accounts{Config: &config.Runtime{}}
			a.DB = db.DB
			change := &service.CaseChange{Record: exampleCase(), Action: tc.action, Conversation: service.CaseConversation{ID: "c", Base: groups.BaseIDs[1], Participants: []string{"u", "other"}}}
			if tc.name == "snapshot" {
				change.Record["title"] = make(chan int)
			}
			r := httptest.NewRequest("POST", casesPath, nil)
			if got := PublishCase(r, a, nil, chat.ChatState{}, "u", change); got != tc.want || len(db.Commands) != len(tc.steps) {
				t.Fatal(got, len(db.Commands))
			}
			if tc.name == "chat" {
				db = testdb.Offline(t, fail)
				a.DB = db.DB
				w := httptest.NewRecorder()
				finishCase(w, r, a, &account.Principal{}, chat.ChatState{}, "u", change)
				if w.Code != 503 {
					t.Fatal(w.Code)
				}
			}
		})
	}
}
