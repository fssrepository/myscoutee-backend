package service

import (
	"strconv"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"github.com/fssrepository/myscoutee-base/server/go/domain/chat/api"
	chats "github.com/fssrepository/myscoutee-base/server/go/domain/chat/service"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func chatFixture(t *testing.T, profile bson.M, steps ...bson.D) (chats.Chats, *testdb.Mock) {
	t.Helper()
	db := testdb.Offline(t, steps...)
	return chats.Chats{Directory: chats.Directory{DB: db.DB}, Profile: profile}, db
}

func TestSharedMessagesUseActorAndAttachmentType(t *testing.T) {
	room := testdb.Rows("chats", bson.M{"id": "chat", "ownerUserId": "me"})
	messages := testdb.Rows("chatMessages", bson.M{"id": "first", "senderAvatar": bson.M{"id": "me"}})
	for _, tc := range []struct {
		name, kind string
		code       int
		steps      []bson.D
	}{
		{"inaccessible", "event", 404, []bson.D{testdb.Rows("chats")}},
		{"wrong kind", "user", 400, []bson.D{room}},
		{"shares query", "asset", 503, []bson.D{room, testdb.Failure()}},
		{"profiles", "event", 503, []bson.D{room, messages, testdb.Failure()}},
		{"active", "event", 200, []bson.D{room, messages, testdb.Rows("users")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, db := chatFixture(t, bson.M{"userId": "me"}, tc.steps...)
			rows, status := SharedMessages(t.Context(), c, "chat", tc.kind)
			if status != tc.code || len(db.Commands) != len(tc.steps) {
				t.Fatal(status, rows, db.Commands)
			}
			if tc.code == 200 {
				q := db.Commands[1].Lookup("filter").Document()
				if len(rows) != 1 || rows[0]["id"] != "first" || q.Lookup("senderAvatar.id").StringValue() != "me" || q.Lookup("attachments.type").StringValue() != tc.kind || q.Lookup("deletedAtIso", "$in").IsZero() {
					t.Fatal(rows, q)
				}
			}
		})
	}
}

func TestContactMemberRequestsValidateBeforeInviting(t *testing.T) {
	me := bson.M{"userId": "me"}
	row := func(channel string, members ...string) bson.D {
		return testdb.Rows("chats", bson.M{"ownerUserId": "me", "id": "chat", "memberIds": members, "pendingMemberIds": bson.A{"pending"}, "channelType": channel})
	}
	empty := testdb.Rows("chats")
	room := row("contact", "me", "a", "b")
	large := make([]string, 101)
	for i := range large {
		large[i] = strconv.Itoa(i)
	}
	for _, tc := range []struct {
		name  string
		user  bson.M
		ids   []string
		code  int
		steps []bson.D
	}{
		{"missing", me, nil, 404, []bson.D{empty}},
		{"event", me, nil, 403, []bson.D{row("mainEvent", "me")}},
		{"workspace", bson.M{"userId": "me", "accountUserId": "parent"}, nil, 403, []bson.D{empty, room}},
		{"blank", me, []string{" "}, 400, []bson.D{room}},
		{"limit", me, large, 400, []bson.D{room}},
		{"not a participant", me, []string{"new"}, 403, []bson.D{row("contact", "other")}},
		{"no changes", me, nil, 200, []bson.D{room, room, testdb.Rows("users")}},
		{"already invited", me, []string{"me", "pending", "me"}, 200, []bson.D{room, room, testdb.Rows("users")}},
		{"lookup failure", me, []string{"new"}, 503, []bson.D{room, testdb.Failure()}},
		{"existing request", me, []string{"new"}, 200, []bson.D{room, testdb.Rows("users", me, bson.M{"userId": "new"}), testdb.Rows("pending"), testdb.Rows("access", bson.M{"status": "pending"}), room, testdb.Rows("users")}},
		{"self account", bson.M{"userId": "me", "accountUserId": "me"}, []string{"new"}, 404, []bson.D{empty, room, testdb.Rows("users")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, db := chatFixture(t, tc.user, tc.steps...)
			got, status := AddContactChatMembers(t.Context(), c, "chat", tc.ids)
			if status != tc.code || len(db.Commands) != len(tc.steps) || status == 200 && got["id"] != "chat" {
				t.Fatal(status, got, db.Commands)
			}
		})
	}
}

func TestActivityPresentationLoadsSelectedStagesAndPropagatesFailures(t *testing.T) {
	rows := []api.Chat{{ChannelType: "contact"}, {ChannelType: "optionalSubEvent"}, {ChatID: "room", ChannelType: "optionalSubEvent", OwnerUserID: "me", OwnerID: "e:s"}}
	steps := []bson.D{
		testdb.Rows("activityMembers"),
		testdb.Rows("activityResources", bson.M{"_id": bson.NewObjectID(), "assetOwnerUserId": "me", "ownerId": "e", "subEventId": "s", "assetAssignmentIds": bson.M{"Transport": bson.A{"asset"}}}, bson.M{"_id": bson.NewObjectID(), "recordId": "id", "assetOwnerUserId": "me", "ownerId": "e", "subEventId": "s"}),
		testdb.Rows("assets", bson.M{"assetId": "asset", "ownerUserId": "me"}),
		testdb.Rows("activitySubEventStageRuntime", bson.M{"ownerId": "e", "subEventId": "s", "groupsCount": 3}),
		testdb.Rows("events", bson.M{"sourceId": "e", "title": "fallback"}, bson.M{"sourceId": "e", "ownerUserId": "me", "title": "mine", "subEvents": bson.A{bson.M{"id": "s"}}}),
	}
	for i := range steps {
		db := testdb.Offline(t, append(steps[:i:i], testdb.Failure())...)
		if result, err := PresentPage(t.Context(), db.DB, rows); err == nil || result != nil || len(db.Commands) != i+1 {
			t.Fatal(i, result, err, db.Commands)
		}
	}
	db := testdb.Offline(t, steps...)
	result, err := PresentPage(t.Context(), db.DB, rows)
	if err != nil || len(result) != 1 || result["room"].NavigationContext["eventTitle"] != "mine" || result["room"].Metrics["groupsCount"] != 3 {
		t.Fatal(result, err)
	}
	steps[4] = testdb.Rows("events", bson.M{"sourceId": "e", "subEvents": bson.A{bson.M{"id": "s", "groups": "wrong"}}})
	db = testdb.Offline(t, steps...)
	if result, err := PresentPage(t.Context(), db.DB, rows); err == nil || result != nil {
		t.Fatal(result, err)
	}
	db = testdb.Offline(t, testdb.Rows("activityMembers"), testdb.Rows("events"))
	if result, err := PresentPage(t.Context(), db.DB, []api.Chat{{ChannelType: "groupSubEvent", OwnerID: "e"}}); err != nil || len(result) != 1 {
		t.Fatal(result, err)
	}
	if got := (activityData{}).metrics(&api.Chat{OwnerID: "s"}, chatOwnerParts{kind: "subEvent", sub: "s"}, 0, 0); got["groupsCount"] != nil {
		t.Fatal(got)
	}
}
