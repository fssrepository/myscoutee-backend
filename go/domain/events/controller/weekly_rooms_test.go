package controller

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"testing"
	"time"

	profiles "github.com/fssrepository/myscoutee-backend/go/domain/accounts/service"
	"github.com/fssrepository/myscoutee-backend/go/domain/affinity/dto"
	affinity "github.com/fssrepository/myscoutee-backend/go/domain/affinity/service"
	chatconfig "github.com/fssrepository/myscoutee-backend/go/domain/chat/config"
	"github.com/fssrepository/myscoutee-backend/go/domain/events/service"
	groups "github.com/fssrepository/myscoutee-backend/go/domain/groups/service"
	"github.com/fssrepository/myscoutee-base/server/go/common/redis"
	auth "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/controller"
	chat "github.com/fssrepository/myscoutee-base/server/go/domain/chat/controller"
	"github.com/fssrepository/myscoutee-base/server/go/domain/notifications/document"
	jobs "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/service"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Set MSC_WEEKLY_TEST_PORT to the loopback port of a disposable MongoDB.
// Start without events, memberships or a precomputed affinity graph.
func TestWeeklyRoomsMongo(t *testing.T) {
	port := os.Getenv("MSC_WEEKLY_TEST_PORT")
	if port == "" {
		t.Skip("requires disposable MongoDB")
	}
	if _, err := strconv.ParseUint(port, 10, 16); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ADMIN_STATS_ENABLED", "false")
	client, err := mongo.Connect(options.Client().SetBSONOptions(&options.BSONOptions{DefaultDocumentM: true, ObjectIDAsHexString: true}).ApplyURI("mongodb://127.0.0.1:" + port).SetDirect(true).SetServerSelectionTimeout(4 * time.Second))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Disconnect(context.Background())
	for _, size := range []int{2, 6, 8} {
		t.Run(strconv.Itoa(size), func(t *testing.T) { checkWeeklyRooms(t, client, size) })
	}
}
func checkWeeklyRooms(t *testing.T, client *mongo.Client, size int) {
	ctx := t.Context()
	db := client.Database("weekly_test_" + bson.NewObjectID().Hex())
	defer db.Drop(context.Background())
	box := jobs.Outbox{DB: db, Demo: true, Routing: jobs.Routing{Workspaces: groups.NotificationWorkspaces}}
	cache := redis.New("127.0.0.1:0")
	cache.Close()
	state := chat.ClientState(&auth.Auth{}, cache, chatconfig.Presentation())
	syncChat := RoomChat(state.Chats(db, true, false, nil))
	scheduler := Scheduler()
	count := func(coll string, filter bson.M) int64 {
		n, err := db.Collection(coll).CountDocuments(ctx, filter)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	var users []bson.M
	n := size
	if size == 2 {
		n = 100
	}
	for i := range n {
		id := fmt.Sprintf("player-%03d", i)
		users = append(users, bson.M{"userId": id, "name": id, "status": "A", "profileStatus": "public", "gender": []string{"Man", "Woman"}[i%2], "gameSettings": bson.M{"enabled": true, "newContacts": true, "met": true}})
	}
	if _, err := db.Collection("users").InsertMany(ctx, users); err != nil {
		t.Fatal(err)
	}
	rate := func(i, j int) {
		user := users[i]
		id, peer := user["userId"].(string), users[j]["userId"].(string)
		q := dto.UserRateRecord{ID: new("score-" + id + "-" + peer), FromUserID: &id, ToUserID: &peer, Mode: new("single"), ScoreGiven: new(9.)}
		_, n, err := affinity.SyncRates(ctx, box, user, dto.UserRatesSyncRequest{Rates: []dto.UserRateRecord{q}}, profiles.RefreshForViewers)
		if err != nil || n != 1 {
			t.Fatalf("rate %s: %d %v", id, n, err)
		}
	}
	run := &jobs.JobRun{Started: time.Date(2026, 12, 30, 3, 0, 0, 0, time.UTC), Config: &document.NotificationRuleConfig{ScheduleSlots: []*document.ScheduleSlot{{Frequency: "weekly", DayOfWeek: new(int32(3)), Time: "03:00", Timezone: "UTC"}}}}
	if size != 6 {
		run.Config.Parameters = []document.ParameterField{{Key: "jobs.process.randomGroups.minRoomSize", NumberValue: new(float64(size))}, {Key: "jobs.process.randomGroups.maxRoomSize", NumberValue: new(float64(size))}}
	}
	assign := func(key string, want int) {
		t.Helper()
		run.Key = key
		rooms, people, err := scheduler.AssignRandomGroups(ctx, box, run, syncChat)
		if err != nil || rooms != want || people != size*want {
			t.Fatalf("%s: rooms=%d users=%d error=%v, want %d rooms", key, rooms, people, err, want)
		}
	}
	change := func(i int, settings bson.M) {
		t.Helper()
		if _, err := db.Collection("users").UpdateOne(ctx, bson.M{"userId": users[i]["userId"]}, bson.M{"$set": settings}); err != nil {
			t.Fatal(err)
		}
	}
	if size != 2 {
		// The default is six. An administrator may choose another even size.
		for i := range users {
			for j := range users {
				if i != j {
					rate(i, j)
				}
			}
		}
		change(1, bson.M{"gameSettings.enabled": false})
		assign(service.RandomRule, 0)
		change(1, bson.M{"gameSettings.enabled": true, "gender": "Man"})
		assign(service.RandomRule, 0)
		change(1, bson.M{"gender": "Woman"})
		assign(service.RandomRule, 1)
		assign(service.RandomRule, 1)
		run.Started = run.Started.AddDate(0, 0, 7)
		assign(service.RandomRule, 0)
		assign(service.MetRule, 1)
		if count("events", bson.M{"acceptedMembers": size, "capacityTotal": size}) != 2 || count("activityMembers", bson.M{}) != int64(2*size) {
			t.Fatal("incorrect weekly room size")
		}
		return
	}
	for i := range users {
		rate(i, i^1)
	}
	if n := count("userAffinityEdges", bson.M{"edgeWeight": bson.M{"$gt": 0}}); n != 50 {
		t.Fatalf("positive pairs: %d", n)
	}
	if count("events", bson.M{}) != 0 || count("activityMembers", bson.M{}) != 0 {
		t.Fatal("unexpected event prerequisite")
	}
	assign(service.MetRule, 0)
	assign(service.RandomRule, 50)
	assign(service.RandomRule, 50)
	for coll, want := range map[string]int64{"events": 50, "activityMembers": 100, "chatMessages": 50, "chats": 100} {
		if n := count(coll, bson.M{}); n != want {
			t.Errorf("%s: got %d want %d", coll, n, want)
		}
	}

	// At the next slot all 50 previous rooms are due for meeting projection.
	// Two players also have a new mutual match and can join both rounds.
	rate(0, 3)
	rate(3, 0)
	run.Started = run.Started.AddDate(0, 0, 7)
	assign(service.RandomRule, 1)
	assign(service.MetRule, 50)
	if n := count("userFriendships", bson.M{}); n != 50 {
		t.Fatalf("first meetings: %d", n)
	}
	if n := count("events", bson.M{"acceptedMemberUserIds": bson.M{"$all": bson.A{"player-000", "player-003"}}}); n != 1 {
		t.Fatalf("new pair: %d", n)
	}

	// Either participant can refuse a third meeting without losing a second.
	change(0, bson.M{"gameSettings.excludeAfterSecondMeeting": true})
	change(3, bson.M{"gameSettings.excludeAfterSecondMeeting": true})
	change(4, bson.M{"gameSettings.enabled": false})
	change(6, bson.M{"gameSettings.met": false})
	change(8, bson.M{"blockedUserIds": bson.A{"player-009"}})
	change(10, bson.M{"workspaceGroupId": "dating-subgroup"})
	change(12, bson.M{"profileStatus": "friends only", "status": "F"})
	for i, kind := range []string{"work", "community", "dating"} {
		if _, err := db.Collection("communityGroups").InsertOne(ctx, bson.M{"_id": kind, "groupType": kind}); err != nil {
			t.Fatal(err)
		}
		change(14+2*i, bson.M{"workspaceGroupId": kind})
		change(15+2*i, bson.M{"workspaceGroupId": kind})
	}
	change(18, bson.M{"gameSettings.newContacts": false})
	// A positive rating alone cannot override either player's new-people switch.
	rate(20, 23)
	rate(23, 20)
	change(23, bson.M{"gameSettings.newContacts": false})
	// With two men and one woman, the two-seat rule must only seat a pair.
	for _, i := range []int{26, 28} {
		rate(i, 31)
		rate(31, i)
	}
	run.Started = run.Started.AddDate(0, 0, 7)
	assign(service.MetRule, 42)
	assign(service.RandomRule, 1)
	if n := count("events", bson.M{"workspaceGroupId": "dating", "acceptedMemberUserIds": bson.M{"$all": bson.A{"player-018", "player-019"}}}); n != 1 {
		t.Fatalf("dating subgroup: %d", n)
	}
	if n := count("events", bson.M{"acceptedMemberUserIds": bson.M{"$all": bson.A{"player-000", "player-003"}}}); n != 2 {
		t.Fatalf("second meeting: %d", n)
	}
}
