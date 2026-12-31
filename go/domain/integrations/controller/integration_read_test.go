package controller

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"github.com/fssrepository/myscoutee-base/server/go/common/redis"
	"github.com/fssrepository/myscoutee-base/server/go/domain/integrations/api"
	"github.com/fssrepository/myscoutee-base/server/go/domain/integrations/config"
	base "github.com/fssrepository/myscoutee-base/server/go/domain/integrations/controller"
	"github.com/fssrepository/myscoutee-base/server/go/domain/integrations/dto"
	platform "github.com/fssrepository/myscoutee-base/server/go/domain/platform/config"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func integrationClient(db *testdb.Mock) *config.Client {
	c := &config.Client{IntegrationClientIdentity: &api.IntegrationClientIdentity{OwnerUserID: "owner", AccessMode: dto.Full}, Profile: bson.M{"userId": "owner", "accountUserId": "account", "workspaceGroupId": "g"}}
	c.Accounts.DB = db.DB
	c.Accounts.Config = &platform.Runtime{}
	return c
}

func integrationRequest(method, id, query, body string) *http.Request {
	r := httptest.NewRequest(method, "/?"+query, strings.NewReader(body))
	r.SetPathValue("id", id)
	r.Header.Set("Content-Type", "application/json")
	return r
}

func TestOperatorAndEventRoutes(t *testing.T) {
	routes := map[string]base.ClientHandler{}
	Register(func(path string, h base.ClientHandler) { routes[path] = h }, redis.Client{}, nil)
	db := testdb.Offline(t, testdb.Rows("events"), testdb.Rows("events"), testdb.Rows("events"))
	c := integrationClient(db)
	c.Operator = true
	for _, mode := range []dto.Mode{dto.Write, dto.Read} {
		c.AccessMode = mode
		_, code := routes["GET /integrations/v1/query/operator/measurements"](c, integrationRequest("GET", "", "size=101", ""))
		if mode == dto.Write && code != 403 || mode == dto.Read && code != 400 {
			t.Fatal(mode, code)
		}
	}
	c.Operator = false
	for i, path := range []string{"GET /integrations/v1/events/{eventId}", "GET /integrations/v1/events/{eventId}/encounters", "POST /integrations/v1/events/{eventId}/invites"} {
		method, _, _ := strings.Cut(path, " ")
		r := integrationRequest(method, "", "", "{}")
		r.SetPathValue("eventId", "event")
		if _, code := routes[path](c, r); code != 404 || db.Commands[i].Lookup("filter", "sourceId").StringValue() != "event" {
			t.Fatal(path, code, db.Commands)
		}
	}
}

func workspaceSteps(kind string) []bson.D {
	return []bson.D{
		testdb.Rows("communityGroups", bson.M{"groupType": kind, "policy": bson.M{"workspace": true}}),
		testdb.Rows("activityMembers", bson.M{"status": "accepted"}),
		testdb.Rows("users", bson.M{"userId": "owner", "accountUserId": "account", "workspaceGroupId": "g"}),
	}
}
func communitySteps() []bson.D {
	return append([]bson.D{testdb.Rows("communityGroups", bson.M{"groupType": "community"})}, workspaceSteps("community")...)
}

func TestReadCampaigns(t *testing.T) {
	for _, tc := range []struct {
		id, q   string
		history bool
		steps   []bson.D
		want    int
	}{
		{"", "", false, []bson.D{testdb.Failure()}, 503},
		{"", "limit=200", false, workspaceSteps("work"), 400},
		{"id", "", false, append(workspaceSteps("work"), testdb.Rows("campaigns")), 404},
		{"id", "", true, append(workspaceSteps("work"), testdb.Failure()), 503},
		{"", "", false, append(workspaceSteps("work"), testdb.Failure()), 503},
	} {
		db := testdb.Offline(t, tc.steps...)
		if _, status := readCampaign(tc.history)(integrationClient(db), integrationRequest("GET", tc.id, tc.q, "")); status != tc.want || len(db.Commands) != len(tc.steps) {
			t.Errorf("%+v %d %d", tc, status, len(db.Commands))
		}
	}
}

func TestReadCommunity(t *testing.T) {
	for _, tc := range []struct {
		resource, id, q string
		want            int
	}{
		{"cases", "id", "", 503}, {"services", "id", "", 503}, {"announcements", "id", "", 503},
		{"cases", "", "limit=0", 400}, {"cases", "", "", 503}, {"services", "", "", 503}, {"announcements", "", "", 400},
		{"announcements", "", "communityId=g&voting=invalid", 400}, {"announcements", "", "communityId=g", 503},
		{"scheduled-tasks", "", "", 503}, {"unknown", "id", "", 404},
	} {
		db := testdb.Offline(t, append(communitySteps(), testdb.Failure())...)
		if _, status := readCommunity(tc.resource)(integrationClient(db), integrationRequest("GET", tc.id, tc.q, "")); status != tc.want {
			t.Errorf("%+v %d %d", tc, status, len(db.Commands))
		}
	}
	for _, tc := range []struct {
		row  bson.D
		want int
	}{{testdb.Failure(), 503}, {testdb.Rows("communityGroups", bson.M{"groupType": "work"}), 403}} {
		if _, code := readCommunity("cases")(integrationClient(testdb.Offline(t, tc.row)), integrationRequest("GET", "", "", "")); code != tc.want {
			t.Fatal(code)
		}
	}
}

func TestPersonalReads(t *testing.T) {
	if _, code := eventPage([]bson.M{}, nil); code != 503 {
		t.Fatal(code)
	}
	for _, tc := range []struct {
		name    string
		handler base.ClientHandler
		id, q   string
		reply   bson.D
		want    int
	}{
		{"asset failed", readAssets, "id", "", testdb.Failure(), 503},
		{"asset missing", readAssets, "id", "", testdb.Rows("assets"), 404},
		{"asset", readAssets, "id", "", testdb.Rows("assets", bson.M{"ownerUserId": "account", "assetId": "id"}), 200},
		{"assets", readAssets, "", "", nil, 200}, {"asset list failed", readAssets, "", "", testdb.Failure(), 503},
		{"event failed", readEvents, "id", "", testdb.Failure(), 503},
		{"event missing", readEvents, "id", "", testdb.Rows("events"), 404},
		{"event", readEvents, "id", "", testdb.Rows("events", bson.M{"creatorUserId": "owner", "sourceId": "id", "workspaceGroupId": "g"}), 200},
		{"events", readEvents, "", "", nil, 200},
		{"bad bucket", readEvents, "", "bucket=unknown", nil, 400},
		{"hosting", readEvents, "", "bucket=hosting", testdb.Failure(), 503},
		{"attending", readEvents, "", "bucket=attending", testdb.Failure(), 503},
		{"ratings", readRatings, "", "", nil, 200},
		{"ratings failed", readRatings, "", "cursor=next&campaignId=c", testdb.Failure(), 503},
		{"group page", readGroups, "", "", testdb.Failure(), 503}, {"group", readGroups, "id", "", testdb.Failure(), 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t)
			db.Respond = func(cmd string, body bson.M) bson.D {
				if len(db.Commands) == 1 && tc.reply != nil {
					return tc.reply
				}
				coll, _ := body[cmd].(string)
				if cmd == "distinct" {
					return bson.D{{Key: "ok", Value: 1}, {Key: "values", Value: bson.A{}}}
				}
				return testdb.Rows(coll)
			}
			got, code := tc.handler(integrationClient(db), integrationRequest("GET", tc.id, tc.q, ""))
			if code != tc.want || code == 200 && got == nil {
				t.Errorf("status %d after %d commands: %v", code, len(db.Commands), got)
			}
		})
	}
}
