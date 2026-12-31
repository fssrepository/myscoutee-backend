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
	chat "github.com/fssrepository/myscoutee-base/server/go/domain/chat/controller"
	"github.com/fssrepository/myscoutee-base/server/go/domain/platform/config"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestAuthenticatedChatHandlers(t *testing.T) {
	t.Setenv("ADMIN_STATS_ENABLED", "false")
	mux := http.NewServeMux()
	state := chat.ChatState{}
	a := &auth.Auth{}
	RegisterChats(mux, a, state)
	RegisterResourceConversations(mux, a, state)
	RegisterSupport(mux, a, state)
	shared, members, service, support := sharedMessages(state), addMembers(state), serviceConversation(state), supportCase(state)
	me := bson.M{"userId": "me"}
	admin := bson.M{"userId": "me", "hostTier": "Admin"}
	room := testdb.Rows("chats", bson.M{"ownerUserId": "me", "id": "c", "channelType": "contact", "memberIds": bson.A{"me"}})
	supportRoom := testdb.Rows("chats", bson.M{"ownerUserId": "me", "id": "c", "channelType": "supportCase"})
	profiles := testdb.Rows("users", me)
	empty := testdb.Rows("chats")
	fail, writeOK := testdb.Failure(), testdb.Written(1)
	const invite = `{"ownerType":"chat","ownerId":"c"}`
	const candidates = "/invite-candidates"
	const memberPath = "/c/members"
	const servicePath = "/service"
	const supportPath = "/c/support-case?userId=target"
	const sharePath = "/c/shared-messages"
	const query = sharePath + "?userId=other&kind=asset"
	for _, tc := range []struct {
		name, path, body string
		handler          auth.AuthHandler
		user             bson.M
		code             int
		steps            []bson.D
	}{
		{"missing viewer", sharePath, "", shared, me, 400, nil},
		{"absent room", query, "", shared, me, 404, []bson.D{empty}},
		{"shares", query, "", shared, me, 200, []bson.D{room, testdb.Rows("chatMessages")}},
		{"bad member list", memberPath, "{", members, me, 400, nil},
		{"invalid target", memberPath, `{"userIds":[" "]}`, members, me, 400, []bson.D{room}},
		{"members", memberPath, `{"userIds":["me"]}`, members, me, 200, []bson.D{room, room, profiles}},
		{"bad invite", candidates, "{", chatInviteCandidates, me, 400, nil},
		{"other owner type", candidates, `{"ownerType":"event"}`, chatInviteCandidates, me, 400, nil},
		{"missing id", candidates, `{"ownerType":"chat"}`, chatInviteCandidates, me, 400, nil},
		{"no actor", candidates, invite, chatInviteCandidates, nil, 401, nil},
		{"lookup error", candidates, invite, chatInviteCandidates, me, 503, []bson.D{fail}},
		{"candidates", candidates, invite, chatInviteCandidates, me, 200, []bson.D{empty}},
		{"bad service", servicePath, "{", service, me, 400, nil},
		{"unknown service", servicePath, "{}", service, me, 400, nil},
		{"campaign", servicePath, `{"serviceContext":"campaign","campaignId":"id"}`, service, me, 200, []bson.D{testdb.Rows("campaigns", bson.M{"ownerUserId": "other"}), testdb.Rows("userRates", bson.M{"n": 1}), empty, writeOK, testdb.Rows("chats", bson.M{"id": "c-campaign-id-me", "ownerUserId": "me"})}},
		{"bad support request", supportPath, "{", support, admin, 400, nil},
		{"not support", supportPath, `{"action":"pick"}`, support, admin, 403, []bson.D{room}},
		{"support", supportPath, `{"userId":"subject","action":"pick"}`, support, admin, 200, []bson.D{supportRoom, testdb.Rows("accessPolicyDefinitions", bson.M{"resourceType": "chat", "permission": "manage", "required": bson.A{"actorCanManageSupportChat"}}), testdb.Rows("accessGrants"), writeOK, testdb.Rows("users"), supportRoom}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			method := "POST"
			if tc.body == "" {
				method = "GET"
			}
			req := httptest.NewRequest(method, "/activities/chats"+tc.path, strings.NewReader(tc.body))
			if _, pattern := mux.Handler(req); pattern == "" {
				t.Fatal("route missing")
			}
			req.SetPathValue("chatId", "c")
			w := httptest.NewRecorder()
			tc.handler(w, req, account.Accounts{Sessions: account.Sessions{DB: db.DB}, Config: &config.Runtime{}}, &account.Principal{User: tc.user})
			if w.Code != tc.code || len(db.Commands) != len(tc.steps) || w.Code == 200 && !json.Valid(w.Body.Bytes()) {
				t.Fatal(w.Code, w.Body.String(), db.Commands)
			}
			if tc.name == "shares" && db.Commands[1].Lookup("filter", "senderAvatar.id").StringValue() != "me" {
				t.Fatal(db.Commands)
			}
			if tc.name == "support" && db.Commands[2].Lookup("filter", "subjectUserId").StringValue() != "subject" {
				t.Fatal(db.Commands)
			}
		})
	}
}
