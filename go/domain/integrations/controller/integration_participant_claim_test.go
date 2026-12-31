package controller

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/integrations/service"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"github.com/fssrepository/myscoutee-base/server/go/common/redis"
	auth "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/controller"
	account "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
	notify "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/api"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func TestParticipantInviteRoutes(t *testing.T) {
	mux := http.NewServeMux()
	RegisterParticipantInvites(mux, &auth.Auth{}, redis.Client{})
	for _, suffix := range []string{"link", "claim"} {
		path := "/auth/me/partner-invite/" + suffix
		if _, pattern := mux.Handler(httptest.NewRequest("POST", path, nil)); pattern != "POST "+path {
			t.Fatal(pattern)
		}
	}
}

func TestParticipantLink(t *testing.T) {
	saved := func(value bson.M) bson.D { return bson.D{{Key: "ok", Value: 1}, {Key: "value", Value: value}} }
	for _, tc := range []struct {
		body  string
		steps []bson.D
		want  int
	}{
		{"{", nil, 400}, {`{"ownerType":"event","entityId":"e"}`, []bson.D{testdb.Rows("events")}, 404},
		{`{"ownerType":"event","entityId":"e"}`, []bson.D{testdb.Rows("events", bson.M{"creatorUserId": "owner", "workspaceGroupId": "g"}), saved(bson.M{"token": "link"}), saved(bson.M{"code": "ref"}), testdb.Rows("deploymentConfigurations", bson.M{"integration": bson.M{"publicBaseUrl": "https://example.org/api"}}), testdb.Rows("users")}, 200},
	} {
		c := integrationClient(testdb.Offline(t, tc.steps...))
		w := httptest.NewRecorder()
		participantLink(w, integrationRequest("POST", "", "", tc.body), c.Accounts, &account.Principal{User: c.Profile})
		if w.Code != tc.want || w.Header().Get("Cache-Control") != "no-store" || w.Code == 200 && !strings.Contains(w.Body.String(), "partnerInvite=link") {
			t.Fatal(w.Code, w.Body.String())
		}
	}
}

func TestParticipantClaim(t *testing.T) {
	t.Setenv("ADMIN_STATS_ENABLED", "false")
	fail, users := testdb.Failure(), testdb.Rows("users")
	for _, tc := range []struct {
		body, user, inviter string
		status              int
		steps               []bson.D
		want                int
	}{
		{"{", "", "", 0, nil, 400},
		{`{"token":"abc"}`, "", "", 409, nil, 409},
		{`{"token":"abc"}`, "", "", 200, nil, 200},
		{`{"token":"abc"}`, "user", "", 200, []bson.D{fail}, 503},
		{`{"token":"abc"}`, "user", "owner", 200, []bson.D{fail}, 503},
		{`{"token":"abc"}`, "user", "owner", 200, []bson.D{users}, 200},
		{`{"token":"abc"}`, "user", "", 200, []bson.D{testdb.Rows("events"), testdb.Rows("affinityConfigs"), testdb.Rows("affinityRecomputeTasks", bson.M{"pendingCounterTracked": true}), testdb.Written(1), users}, 200},
	} {
		db := testdb.Offline(t, tc.steps...)
		c := integrationClient(db)
		handler := participantClaim(redis.Client{}, func(_ context.Context, conn *mongo.Database, user bson.M, token string, outbox notify.NotificationDelivery) (service.ClaimResult, int) {
			if conn != db.DB || token != "abc" || outbox == nil || user["userId"] != "owner" {
				t.Fatal(user, token)
			}
			return service.ClaimResult{ChangedUser: tc.user, InvitedBy: tc.inviter, Response: bson.M{"eventId": "e"}}, tc.status
		})
		w := httptest.NewRecorder()
		handler(w, integrationRequest("POST", "", "", tc.body), c.Accounts, &account.Principal{User: c.Profile})
		if w.Code != tc.want || w.Header().Get("Cache-Control") != "no-store" || len(db.Commands) != len(tc.steps) || w.Code == 200 && strings.TrimSpace(w.Body.String()) != `{"eventId":"e"}` {
			t.Fatal(tc, w.Code, w.Body.String(), len(db.Commands))
		}
	}
}

func TestAssetPartnerLink(t *testing.T) {
	const input = `{"ownerType":"asset","assetType":"Transport","entityId":"a","userId":"other"}`
	code := bson.D{{Key: "ok", Value: 1}, {Key: "value", Value: bson.M{"code": "ref"}}}
	for _, tc := range []struct {
		body  string
		reads []bson.D
		want  int
	}{
		{`{"ownerType":"asset","entityId":" "}`, nil, 400},
		{input, []bson.D{testdb.Failure()}, 503},
		{input, []bson.D{code, testdb.Failure()}, 503},
		{input, []bson.D{code, testdb.Written(1)}, 200},
	} {
		db := testdb.Offline(t, tc.reads...)
		c := integrationClient(db)
		p := &account.Principal{User: c.Profile}
		p.UserID = "owner"
		w := httptest.NewRecorder()
		participantLink(w, integrationRequest("POST", "", "", tc.body), c.Accounts, p)
		if w.Code != tc.want || len(db.Commands) != len(tc.reads) {
			t.Fatal(w.Code, w.Body.String(), db.Commands)
		}
		if tc.want == 200 {
			if !strings.Contains(w.Body.String(), `/game?affiliate=ref&sharedAsset=myscoutee%3Atoken%3A`) ||
				db.Commands[0].Lookup("query", "_id").StringValue() != "owner" ||
				db.Commands[1].Lookup("documents", "0", "assetType").StringValue() != "Transport" ||
				db.Commands[1].Lookup("documents", "0", "entityId").StringValue() != "a" {
				t.Fatal(w.Body.String(), db.Commands)
			}
		}
	}
}
