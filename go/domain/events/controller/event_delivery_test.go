package controller

import (
	"github.com/fssrepository/myscoutee-backend/go/domain/events/service"
	"github.com/fssrepository/myscoutee-base/server/go/common/redis"
	chat "github.com/fssrepository/myscoutee-base/server/go/domain/chat/controller"
	"go.mongodb.org/mongo-driver/v2/bson"
	"testing"
)

func TestRestoreParticipationRoute(t *testing.T) {
	for _, name := range []string{"absent", "pending", "accepted", "named", "child"} {
		t.Run(name, func(t *testing.T) {
			data := adminData()
			event := data["events"][0]
			event["creatorUserId"] = "v"
			event["ownerUserId"] = "v"
			event["capacityMax"] = 10
			user := data["activityMembers"][0]
			user["role"] = "Member"
			user["status"] = "suppressed"
			user["statusBeforeSuppression"] = "accepted"
			user["suppressionRootOwnerId"] = "e"
			switch name {
			case "absent":
				delete(data, "activityMembers")
			case "pending":
				user["statusBeforeSuppression"] = "pending"
			case "named":
				data["users"] = []bson.M{{"userId": "u", "name": "Member"}}
			case "child":
				data["activityMembers"] = append(data["activityMembers"], bson.M{"ownerType": "group", "ownerId": "e:s:g", "userId": "u", "status": "suppressed", "statusBeforeSuppression": "accepted", "suppressionRootOwnerId": "e"})
			}
			data.verify(t, "POST", "/restore", `{"sourceId":"e"}`, 200, 0)
		})
	}
}
func TestExtraEventRequests(t *testing.T) {
	adminData().verify(t, "GET", "?userId=u", "", 200)
	for _, name := range []string{"repair", "pending", "priority", "cancel", "only", "stage", "paid", "generated", "definition"} {
		t.Run(name, func(t *testing.T) {
			data := adminData()
			e := data["events"][0]
			url, body := "/publish", `{"sourceId":"e"}`
			switch name {
			case "repair":
				delete(data, "activityMembers")
			case "pending":
				e["cancelledAtIso"] = "then"
			case "priority":
				e["autoInviter"] = true
				e["status"] = "DR"
			case "cancel":
				url = "/cancel"
				e["creatorUserId"] = "v"
				e["ownerUserId"] = "v"
				delete(data, "activityMembers")
				data["payments"] = []bson.M{{"_id": "p", "userId": "u", "recipientUserId": "v", "eventChangeRefundEligible": true, "status": "captured", "refundRequestStatus": "approved", "amount": 2}}
			case "only":
				delete(data, "activityMembers")
				url = "/trash"
				body = `{"sourceId":"e","checkoutState":"deleted","removeMembershipOnly":true}`
			case "stage":
				url = "/stage-action"
				body = `{"sourceId":"e","subEventId":"s","action":"close-stage"}`
				e["subEvents"] = bson.A{bson.M{"id": "s", "stageStatus": "E"}}
			case "paid":
				url = "/sync"
				body = `{"id":"e","capacityMax":3,"paymentSessionId":"p"}`
				data["payments"] = []bson.M{{"_id": "p", "userId": "u", "sourceId": "e"}}
			case "generated":
				url = "/sync"
				body = `{"id":"e","ticketing":true}`
				e["generated"] = true
			case "definition":
				data["events"] = append(data["events"], bson.M{"sourceId": "e", "status": "A", "ownerUserId": "u", "creatorUserId": "u", "title": "new"})
				url = "/sync"
				body = `{"id":"e","title":"new"}`
				e["status"] = "DR"
				data["eventWatchSubscriptions"] = []bson.M{{"userId": "w"}}
			}
			if name == "stage" {
				data.verify(t, "POST", url, body, 503)
				return
			}
			if name == "paid" || name == "definition" {
				data.verify(t, "POST", url, body, 200, 0)
				return
			}
			data.verify(t, "POST", url, body, 200)
		})
	}
}
func TestDeliverPublication(t *testing.T) {
	for _, name := range []string{"none", "scope", "empty", "pending", "watchers", "review", "priority"} {
		t.Run(name, func(t *testing.T) {
			data := adminData()
			e := data["events"][0]
			plan := &service.EventAction{ID: "e", Actor: "u", Event: e}
			want := 503
			switch name {
			case "none":
				delete(data, "events")
			case "scope":
				e["workspaceGroupId"] = "other"
			case "empty":
				delete(data, "activityMembers")
			case "pending":
				plan.Before = bson.M{"pendingMemberUserIds": []string{"v"}, "invitedMemberUserIds": []string{"v"}}
			case "watchers":
				data["eventWatchSubscriptions"] = []bson.M{{"userId": "w"}}
				want = 200
			case "review":
				e["subEvents"] = bson.A{bson.M{"id": "s", "stageStatus": "RS", "capacityMax": 4, "tournamentGroupCapacityMin": 2, "tournamentLeaderboardType": "Score"}}
			case "priority":
				e["autoInviter"] = true
				want = 200
			}
			run := func(at int) int {
				db := data.fixture(t, at)
				a := eventAccessFor(db)
				code := deliverPublication(t.Context(), a.a, a.user, redis.Client{}, chat.ChatState{}, plan, LifecycleWork())
				if code != want && at == 0 || at > 0 && code != 503 {
					t.Errorf("%s status %d at %d %s", name, code, at, operations(db))
				}
				return len(db.Commands)
			}
			n := run(0)
			if name == "watchers" {
				for i := 1; i <= n; i++ {
					run(i)
				}
			}
		})
	}
	if Scheduler().Meetings(t.Context(), nil, "e", "title", "invalid", nil) == nil {
		t.Fatal("invalid date")
	}
	db := routeData{}.fixture(t, 1)
	a := eventAccessFor(db)
	if RoomChat(chat.ChatState{}.Chats(db.DB, true, false, a.user))(t.Context(), service.RoomAssignment{Room: bson.M{"sourceId": "e"}}, "hi", "message") != 503 {
		t.Fatal("sync")
	}
}

func TestReopeningCleanup(t *testing.T) {
	db := routeData{}.fixture(t, 1)
	a := eventAccessFor(db)
	effects := ReopeningEffects(t.Context(), a.a, a.user, "e")
	if err := effects.Cleanup([]string{"v"}, "now"); err == nil {
		t.Fatal("missing resource error")
	}
}
