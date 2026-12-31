package service

import (
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"testing"
)

func TestUpdateSupportCaseRequiresMatchingAdminAndPolicy(t *testing.T) {
	t.Setenv("ADMIN_STATS_ENABLED", "false")
	admin := bson.M{"userId": "admin", "hostTier": "Admin"}
	support := bson.M{"_id": "admin-copy", "id": "chat", "ownerUserId": "admin", "channelType": "supportCase"}
	room := testdb.Rows("chats", support)
	copies := testdb.Rows("chats", support, bson.M{"id": "chat", "supportBaseGroupId": "other", "channelType": "supportCase"}, bson.M{"id": "chat", "channelType": "contact"})
	policy := testdb.Rows("accessPolicyDefinitions", bson.M{"resourceType": "chat", "permission": "manage", "required": bson.A{"actorCanManageSupportChat"}})
	grants := testdb.Rows("accessGrants")
	fail, write, users := testdb.Failure(), testdb.Written(1), testdb.Rows("users")
	for _, tc := range []struct {
		name, id, action string
		actor            bson.M
		code             int
		steps            []bson.D
	}{
		{"blank", "", "pick", admin, 400, nil},
		{"not found", "chat", "pick", admin, 403, []bson.D{testdb.Rows("chats")}},
		{"read failure", "chat", "pick", admin, 503, []bson.D{fail}},
		{"member", "chat", "pick", bson.M{"userId": "admin"}, 403, []bson.D{room}},
		{"ordinary", "chat", "pick", admin, 403, []bson.D{testdb.Rows("chats", bson.M{"ownerUserId": "admin"})}},
		{"other base", "chat", "pick", bson.M{"userId": "admin", "hostTier": "Admin", "workspaceGroupId": "work"}, 403, []bson.D{room}},
		{"policy error", "chat", "pick", admin, 503, []bson.D{room, fail}},
		{"no permission", "chat", "pick", admin, 403, []bson.D{room, testdb.Rows("accessPolicyDefinitions")}},
		{"unknown", "chat", "other", admin, 400, []bson.D{room, policy, grants}},
		{"owner read", "chat", "pick", admin, 503, []bson.D{testdb.Rows("chats", bson.M{"ownerUserId": "admin", "channelType": "supportCase", "memberIds": bson.A{"target"}}), policy, grants, fail}},
		{"update failed", "chat", "solve", admin, 503, []bson.D{room, policy, grants, fail}},
		{"counter failed", "chat", "pick", admin, 503, []bson.D{room, policy, grants, write, fail}},
		{"assigned", "chat", " PICK ", admin, 200, []bson.D{copies, policy, grants, write, users, room}},
		{"released", "chat", "unpick", admin, 200, []bson.D{room, policy, grants, write, users, room}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, db := chatFixture(t, tc.actor, tc.steps...)
			result, status := UpdateSupportCase(t.Context(), c, tc.id, "target", tc.action)
			if status != tc.code || len(db.Commands) != len(tc.steps) {
				t.Fatal(status, result, db.Commands)
			}
			if tc.code == 200 {
				state := db.Commands[3].Lookup("updates", "0", "u", "$set", "supportCase").Document()
				if tc.name == "assigned" && (state.Lookup("status").StringValue() != "picked" || state.Lookup("assignee", "userId").StringValue() != "admin") || tc.name == "released" && state.Lookup("status").StringValue() != "pending" {
					t.Fatal(state)
				}
				if db.Commands[2].Lookup("filter", "subjectUserId").StringValue() != "target" {
					t.Fatal(db.Commands)
				}
			}
		})
	}
}

func TestSendAdminSupportMessageScopesAndReplays(t *testing.T) {
	actor := testdb.Rows("users", bson.M{"userId": "admin", "hostTier": "Admin"})
	scoped := testdb.Rows("users", bson.M{"userId": "admin", "hostTier": "Admin", "workspaceGroupId": "myscoutee-work"})
	moderator := testdb.Rows("users", bson.M{"userId": "moderator", "workspaceGroupId": "group"})
	work := testdb.Rows("communityGroups", bson.M{"_id": "group", "groupType": "work", "name": "Team"})
	user := bson.M{"userId": "user"}
	member := bson.M{"userId": "user", "workspaceGroupId": "group"}
	req := bson.M{"adminUserId": "admin", "text": "Reply"}
	groupReq := bson.M{"adminUserId": "moderator", "text": "Reply"}
	stable := bson.M{"adminUserId": "admin", "text": "Reply", "id": "original"}
	fail := testdb.Failure()
	saved := chatResult(bson.M{"id": "c-support-admin-user"})
	for _, tc := range []struct {
		name            string
		target, request bson.M
		code            int
		steps           []bson.D
	}{
		{"no target", nil, req, 400, nil}, {"no actor", user, nil, 400, nil}, {"no text", user, bson.M{"adminUserId": "admin"}, 400, nil},
		{"admin unavailable", user, req, 503, []bson.D{fail}},
		{"directory unavailable", member, req, 503, []bson.D{actor, fail}},
		{"wrong base", member, req, 404, []bson.D{actor, work}},
		{"wrong workspace", member, groupReq, 403, []bson.D{testdb.Rows("users"), work}},
		{"message lookup", user, stable, 503, []bson.D{actor, fail}},
		{"replay", user, stable, 200, []bson.D{actor, testdb.Rows("chatMessages", bson.M{"id": "original", "text": "previous"}), actor}},
		{"write", user, req, 503, []bson.D{actor, fail}},
		{"refresh counters", member, req, 503, []bson.D{scoped, work, saved, saved, fail}},
		{"workspace message", member, groupReq, 503, []bson.D{moderator, work, saved, saved, fail}},
		{"stable message", user, stable, 503, []bson.D{actor, testdb.Rows("chatMessages"), saved, saved, testdb.Rows("users"), fail}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, db := chatFixture(t, nil, tc.steps...)
			result, status := SendAdminSupportMessage(t.Context(), c, tc.target, tc.request, "picked")
			if status != tc.code || len(db.Commands) != len(tc.steps) {
				t.Fatal(status, result, db.Commands)
			}
			switch tc.name {
			case "replay":
				if result["text"] != "previous" {
					t.Fatal(result)
				}
			case "refresh counters":
				if db.Commands[2].Lookup("update", "$set", "supportBaseGroupId").StringValue() != "myscoutee-work" {
					t.Fatal(db.Commands[2])
				}
			case "workspace message":
				if db.Commands[2].Lookup("update", "$set", "channelType").StringValue() != "groupSupport" || db.Commands[4].Lookup("insert").StringValue() != "chatMessages" {
					t.Fatal(db.Commands)
				}
			case "stable message":
				if db.Commands[5].Lookup("documents", "0", "id").StringValue() != "original" {
					t.Fatal(db.Commands[5])
				}
			}
		})
	}
}
