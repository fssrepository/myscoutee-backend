package controller

import (
	"context"
	"slices"
	"testing"

	affinity "github.com/fssrepository/myscoutee-backend/go/domain/affinity/api"
	chatconfig "github.com/fssrepository/myscoutee-backend/go/domain/chat/config"
	"github.com/fssrepository/myscoutee-backend/go/domain/events/service"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"github.com/fssrepository/myscoutee-base/server/go/common/redis"
	auth "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/controller"
	chat "github.com/fssrepository/myscoutee-base/server/go/domain/chat/controller"
	"github.com/fssrepository/myscoutee-base/server/go/domain/chat/dto"
	"github.com/fssrepository/myscoutee-base/server/go/domain/notifications/document"
	jobs "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/service"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func TestScheduledRandomRooms(t *testing.T) {
	ctx := t.Context()
	db := testdb.Offline(t)
	box := jobs.Outbox{DB: db.DB, Demo: true}
	box.Routing.Workspaces = func(context.Context, *mongo.Database, []string) (map[string]jobs.Workspace, error) {
		return map[string]jobs.Workspace{"office": {BaseID: "work"}}, nil
	}
	scheduler := Scheduler()
	eligible := []string{"a", "b"}
	scheduler.Graph = func(_ context.Context, _ *mongo.Database, ids []string) (*affinity.GraphSnapshot, error) {
		ids = slices.Clone(ids)
		slices.Sort(ids)
		if !slices.Equal(ids, eligible) {
			t.Fatalf("ineligible participants: %v", ids)
		}
		graph := &affinity.GraphSnapshot{Users: ids, Edges: []affinity.Edge{{Left: "a", Right: "b", Weight: 1}}}
		if slices.Contains(ids, "waiting") {
			graph.Edges = append(graph.Edges, affinity.Edge{Left: "a", Right: "waiting", Weight: 2})
		}
		return graph, nil
	}
	var profiles, events, roster []bson.M
	for _, id := range []string{"a", "b", "hidden", "waiting"} {
		visibility := "public"
		if id == "hidden" {
			visibility = "friends only"
		}
		gender := "man"
		if id == "a" {
			gender = "woman"
		}
		profiles = append(profiles, bson.M{"userId": id, "name": id, "gender": gender, "profileStatus": visibility})
	}
	for _, id := range []string{"selected", "work", "small", "inactive"} {
		event := bson.M{"sourceId": id, "status": "A", "title": "Meet", "capacityMax": 4,
			"subEvents": bson.A{bson.M{"id": "stage", "stageStatus": "A", "tournamentGroupCapacityMin": 2, "tournamentGroupCapacityMax": 2}}}
		if id == "work" {
			event["workspaceGroupId"] = "office"
		}
		if id == "inactive" {
			event["status"] = "D"
		}
		events = append(events, event)
		for _, uid := range []string{"a", "b", "hidden", "waiting"} {
			status := "accepted"
			if uid == "waiting" || uid == "b" && id == "small" {
				status = "pending"
			}
			roster = append(roster, bson.M{"ownerType": "event", "ownerId": id, "userId": uid, "status": status})
		}
	}
	const room = "random-room:selected:stage:stage:group:1"
	members := []string{"a", "b"}
	run := &jobs.JobRun{JobRule: jobs.JobRule{Key: service.RandomRule}, Config: &document.NotificationRuleConfig{
		Parameters: []document.ParameterField{{Key: "jobs.process.randomGroups.sourceEventIds", TextValue: "selected,work; small inactive"}},
	}}
	// Repeat a scheduled assignment with its existing two-member room.
	existing := bson.M{"_id": room, "sourceId": room, "version": int64(1), "acceptedMembers": 2, "acceptedMemberUserIds": members, "full": true}
	var marker bson.M
	writes, syncs := 0, 0
	db.Respond = func(name string, cmd bson.M) bson.D {
		coll := cmd[name].(string)
		if name == "find" {
			f := cmd["filter"].(bson.M)
			switch coll {
			case "events":
				if f["syncKey"] == "scheduler:random-room:"+room {
					return testdb.Rows(coll, existing)
				}
				if f["sourceId"] != nil {
					ids := f["sourceId"].(bson.M)["$in"].(bson.A)
					excluded := f["workspaceGroupId"].(bson.M)["$nin"].(bson.A)
					if !slices.Equal(ids, bson.A{"selected", "work", "small", "inactive"}) || !slices.Equal(excluded, bson.A{"office"}) {
						t.Fatal(f)
					}
					return testdb.Rows(coll, events...)
				}
			case "users":
				return testdb.Rows(coll, profiles...)
			case "activitySubEventStageRuntime", "activityEventRuntimeItems":
				return testdb.Rows(coll)
			case "activityMembers":
				filter, _ := f["ownerId"].(bson.M)
				owners, _ := filter["$in"].(bson.A)
				if f["ownerId"] == room || slices.Contains(owners, room) {
					return testdb.Rows(coll, bson.M{"ownerId": room, "userId": "a", "status": "accepted"}, bson.M{"ownerId": room, "userId": "b", "status": "accepted"})
				}
				return testdb.Rows(coll, roster...)
			case "schedulerPlanMarkers":
				if marker != nil {
					return testdb.Rows(coll, marker)
				}
				return testdb.Rows(coll)
			}
		}
		if name == "update" {
			switch coll {
			case "schedulerPlanMarkers":
				marker = cmd["updates"].(bson.A)[0].(bson.M)["u"].(bson.M)["$set"].(bson.M)
				writes++
				return testdb.Written(1)
			case "events", "activityEventRuntimeItems":
				return testdb.Written(1)
			}
		}
		t.Fatalf("unexpected %s on %s", name, coll)
		return testdb.Failure()
	}
	capacity := 2
	syncChat := func(_ context.Context, a service.RoomAssignment, body, kind string) int {
		if a.Changed || a.Room["sourceId"] != room || a.Room["visibility"] != "Invitation only" || a.Room["full"] != (capacity == 2) || !slices.Equal(a.Members, members) || body == "" || kind != "random-room-welcome" {
			t.Fatalf("wrong room: %+v", a)
		}
		if a.Room["capacityMin"] != 2 || a.Room["capacityMax"] != capacity {
			t.Fatalf("wrong capacity: %+v", a.Room)
		}
		syncs++
		return 200
	}
	for i := range 3 {
		if i == 2 {
			// A third eligible member must not turn a balanced pair into a 2+1 room.
			eligible = append(eligible, "waiting")
			capacity = 4
			existing["full"] = false
			events[0]["subEvents"].(bson.A)[0].(bson.M)["tournamentGroupCapacityMax"] = capacity
			for _, row := range roster {
				if row["ownerId"] == "selected" && row["userId"] == "waiting" {
					row["status"] = "accepted"
				}
			}
		}
		plans, affected, err := scheduler.AssignRandomGroups(ctx, box, run, syncChat)
		if err != nil || plans != 1 || affected != 2 {
			t.Fatalf("repeat: rooms=%d users=%d err=%v", plans, affected, err)
		}
	}
	if syncs != 3 || writes != 1 || marker["ownerId"] != room {
		t.Fatalf("syncs=%d markers=%d %v", syncs, writes, marker)
	}
}

// A normal reply clears only the sender's previous unread count. Editing
// the reply must change both previews without recording another delivery.
func TestRoomReplyAndEdit(t *testing.T) {
	ctx := t.Context()
	fixture := testdb.Offline(t)
	db := fixture.DB
	// A closed client models a stream outage without dialing Redis.
	client := redis.New("127.0.0.1:0")
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	state := chat.ClientState(&auth.Auth{}, client, chatconfig.Presentation())
	var message bson.M
	owners := []bson.M{}
	for _, uid := range []string{"a", "b"} {
		owners = append(owners, bson.M{"_id": uid, "ownerUserId": uid, "id": "room", "ownerId": "room", "channelType": "mainEvent", "memberIds": bson.A{"a", "b"}, "unread": 1})
	}
	sends, edits, previews := 0, 0, 0
	fixture.Respond = func(name string, cmd bson.M) bson.D {
		coll := cmd[name].(string)
		switch name {
		case "find":
			switch coll {
			case "chats":
				return testdb.Rows(coll, owners...)
			case "notificationOutbox":
				return testdb.Rows(coll, bson.M{"_id": "existing", "status": "pending"})
			case "accessGrants", "deploymentConfigurations":
				return testdb.Rows(coll)
			case "accessPolicyDefinitions":
				key := cmd["filter"].(bson.M)["policyKey"]
				return testdb.Rows(coll, bson.M{"policyKey": key, "permission": key, "resourceType": "chat", "status": "active", "required": bson.A{"actorMatchesSubject", "noExplicitDeny", "actorCanAccessChat"}})
			case "users":
				return testdb.Rows(coll, bson.M{"userId": "a", "name": "Alice"}, bson.M{"userId": "b", "name": "Bea"})
			case "chatMessages":
				if message != nil {
					return testdb.Rows(coll, message)
				}
				return testdb.Rows(coll)
			}
		case "aggregate":
			if coll == "notificationOutbox" {
				return testdb.Rows(coll, bson.M{"n": int64(1)})
			}
		case "findAndModify":
			if coll == "notificationOutbox" {
				return bson.D{{Key: "ok", Value: 1}, {Key: "value", Value: bson.M{"_id": "existing", "status": "pending"}}}
			}
		case "insert":
			if coll == "chatMessages" {
				doc := cmd["documents"].(bson.A)[0].(bson.M)
				if doc["text"] == "Hello" {
					if message != nil && message["id"] == doc["id"] {
						return testdb.DuplicateKey()
					}
					message = doc
					sends++
				}
				return testdb.Written(1)
			}
		case "update":
			switch coll {
			case "chatMessages":
				message = cmd["updates"].(bson.A)[0].(bson.M)["u"].(bson.M)
				edits++
				return testdb.Written(1)
			case "chats":
				if edits != 0 {
					update := cmd["updates"].(bson.A)[0].(bson.M)["u"].(bson.M)
					fields := update["$set"].(bson.M)
					inc, _ := update["$inc"].(bson.M)
					if fields["lastMessage"] != "Edited" || fields["lastSenderId"] != "a" || fields["unread"] != nil || inc["unread"] != nil {
						t.Fatal("edit changed unread or lost the preview", update)
					}
					previews++
				}
				return testdb.Written(1)
			case "users", "notificationRuleConfigs":
				return testdb.Written(1)
			}
		}
		t.Fatalf("unexpected %s on %s", name, coll)
		return testdb.Failure()
	}
	member := state.Chats(db, true, false, bson.M{"userId": "a", "name": "Alice"})
	room := service.RoomAssignment{Room: bson.M{"sourceId": "room", "eventType": "random-room"}, Members: []string{"a", "b"}}
	body, kind := room.Welcome(nil)
	if status := RoomChat(member)(ctx, room, body, kind); status != 200 {
		t.Fatalf("room setup: %d", status)
	}
	var id string
	for range 2 {
		reply, status := member.WriteMessage(ctx, "room", "", "send", "", "reply-1", dto.MessageRequest{Text: "Hello"})
		if status != 200 {
			t.Fatalf("send: %d", status)
		}
		id, _ = reply["id"].(string)
	}
	peer := state.Chats(db, true, false, bson.M{"userId": "b", "name": "Bea"})
	if _, status := peer.WriteMessage(ctx, "room", id, "edit", "", "", dto.MessageRequest{Text: "other edit"}); status != 403 {
		t.Fatalf("editing another user's reply: %d", status)
	}
	if _, status := member.WriteMessage(ctx, "room", id, "edit", "", "", dto.MessageRequest{Text: "Edited"}); status != 200 {
		t.Fatalf("edit: %d", status)
	}
	if sends != 1 || edits != 1 || previews != 1 || message["text"] != "Edited" || message["id"] != id {
		t.Fatal(sends, edits, message)
	}
}
