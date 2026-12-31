package controller

import (
	"github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
	"github.com/fssrepository/myscoutee-backend/go/domain/events/service"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"github.com/fssrepository/myscoutee-base/server/go/common/redis"
	chat "github.com/fssrepository/myscoutee-base/server/go/domain/chat/controller"
	"go.mongodb.org/mongo-driver/v2/bson"
	"strings"
	"testing"
)

const eventOwner = `{"ownerType":"event","ownerId":"e"}`
const communityOwner = `{"ownerType":"community","ownerId":"g"}`
const assetOwner = `{"ownerType":"asset","ownerId":"a"}`
const memberPath = "/members"
const actionPath = memberPath + "/action"
const invitePath = memberPath + "/invite"
const replacePath = memberPath + "/replace"
const summariesPath = memberPath + "/summaries"
const syncPath = memberPath + "/sync"

func memberBody(owner, fields string) string { return `{"owner":` + owner + fields + `}` }
func memberAction(owner, target, action string) string {
	return memberBody(owner, `,"targetUserId":"`+target+`","action":"`+action+`"`)
}
func TestMemberRequests(t *testing.T) {
	fail := []bson.D{testdb.Failure()}
	group := memberBody(communityOwner, "")
	checkRoutes(t,
		routeCase{summariesPath, "{", 400, nil}, routeCase{summariesPath, "{}", 400, nil}, routeCase{summariesPath, `{"owners":[{}]}`, 200, nil}, routeCase{summariesPath, `{"owners":[` + eventOwner + `]}`, 503, fail},
		routeCase{memberPath, "", 400, nil}, routeCase{memberPath + "?ownerType=event", "", 400, nil}, routeCase{memberPath + "?ownerType=event&ownerId=e&pendingOnly=x", "", 400, nil}, routeCase{memberPath + "?ownerType=event&ownerId=e", "", 503, fail},
		routeCase{syncPath, "{", 400, nil}, routeCase{invitePath, "{}", 400, nil}, routeCase{invitePath, memberBody(eventOwner, ""), 503, fail}, routeCase{invitePath, memberBody(`{"ownerType":"chat"}`, ""), 400, nil},
		routeCase{invitePath, group, 503, fail}, routeCase{actionPath, group, 503, fail}, routeCase{syncPath, group, 503, fail}, routeCase{syncPath, memberBody(`{"ownerType":"community"}`, ""), 400, nil},
		routeCase{actionPath, memberAction(assetOwner, "v", "accept"), 503, fail}, routeCase{replacePath, "{", 400, nil}, routeCase{replacePath, "{}", 200, nil},
	)
	for _, tc := range []struct{ url, body string }{{summariesPath, `{"owners":[` + communityOwner + `]}`}, {syncPath, group}} {
		a := eventAccessFor(testdb.Offline(t))
		delete(a.user, "userId")
		if w := a.request("POST", tc.url, tc.body); w.Code != 401 {
			t.Fatal(w.Code)
		}
	}
}
func TestCommunityMemberRoutes(t *testing.T) {
	data := routeData{"communityGroups": {{"_id": "g", "ownerUserId": "u", "name": "Group"}}, "activityMembers": {{"_id": "m", "ownerId": "g", "userId": "u", "role": "Admin", "status": "accepted"}}, "users": {{"userId": "u"}}}
	data.verify(t, "GET", memberPath+"?ownerType=community&ownerId=g", "", 200)
	data.verify(t, "POST", syncPath, memberBody(communityOwner, ""), 200)
	data.verify(t, "POST", summariesPath, `{"owners":[`+communityOwner+`,`+communityOwner+`]}`, 200)
	data.verify(t, "POST", invitePath, memberBody(communityOwner, `,"userIds":[]`), 200)
	data.verify(t, "POST", actionPath, memberAction(communityOwner, "v", "grant-vote"), 200)
}
func TestMemberResponses(t *testing.T) {
	data := adminData()
	data.verify(t, "POST", summariesPath, `{"owners":[`+eventOwner+`]}`, 200)
	data.verify(t, "GET", memberPath+"?ownerType=event&ownerId=e&pendingOnly=true", "", 200)
	data.verify(t, "POST", syncPath, memberBody(eventOwner, `,"knownItems":[{},{"id":"a"},{"id":"a","revision":"r"}]`), 200)
	data.verify(t, "POST", invitePath, memberBody(eventOwner, `,"userIds":[]`), 200, 0)
	data.verify(t, "POST", actionPath, memberBody(eventOwner, ""), 200, 0)
	delete(data, "accessPolicyDefinitions")
	data.verify(t, "POST", actionPath, memberBody(eventOwner, ""), 200)
}
func memberData(status string) routeData {
	data := eventData()
	data["notificationOutbox"] = []bson.M{{"_id": "notice", "status": "pending"}}
	data["activityMembers"] = []bson.M{{"_id": "m", "ownerType": "event", "ownerId": "e", "userId": "v", "status": status, "role": "Member"}}
	data["users"] = []bson.M{{"userId": "v", "name": "Guest"}}
	data["assets"] = []bson.M{{"assetId": "a", "ownerUserId": "u", "requests": bson.A{}}}
	return data
}
func TestManagedMemberRoutes(t *testing.T) {
	for _, name := range []string{"role", "organizer", "accept", "remove", "disqualify", "reinstate", "asset", "scoped", "group", "subEvent", "invite"} {
		t.Run(name, func(t *testing.T) {
			data := memberData("accepted")
			member := data["activityMembers"][0]
			url, body := actionPath, memberAction(eventOwner, "v", name)
			switch name {
			case "role":
				body = memberAction(eventOwner, "v", "promote-admin")
			case "organizer":
				data = adminData()
				body = memberAction(eventOwner, "u", "set-organizer-only")
			case "accept":
				member["status"] = "pending"
				member["requestKind"] = "approval"
			case "reinstate":
				member["status"] = "disqualified"
			case "asset":
				body = memberAction(assetOwner, "v", "remove")
			case "scoped":
				body = memberBody(assetOwner, `,"eventId":"e","subEventId":"s","action":"remove","targetUserId":"v","assetRequestId":"r"`)
				data["assets"][0]["requests"] = bson.A{bson.M{"id": "r", "userId": "v", "status": "accepted", "requestKind": "borrow", "booking": bson.M{"eventId": "e", "subEventId": "s"}}}
			case "group", "subEvent":
				member["ownerType"] = name
				member["userId"] = "u"
				action := "remove"
				if name == "group" {
					action = "accept"
					member["requestKind"] = "invite"
					member["status"] = "pending"
				}
				body = memberAction(`{"ownerType":"`+name+`","ownerId":"e"}`, "u", action)
			case "invite":
				data["users"] = append(data["users"], bson.M{"userId": "u"})
				url = invitePath
				body = memberBody(eventOwner, `,"userIds":["v"]`)
				delete(data, "activityMembers")
			}
			data.verify(t, "POST", url, body, 200, 0)
		})
	}
}
func TestPublishRemoval(t *testing.T) {
	for _, name := range []string{"self", "pending", "promote", "other", "announce", "tournament", "child"} {
		t.Run(name, func(t *testing.T) {
			data := eventData()
			data["notificationOutbox"] = []bson.M{{"_id": "notice", "status": "pending"}}
			change := &service.EventRemoval{}
			change.Event = data["events"][0]
			target := "v"
			switch name {
			case "self", "pending", "promote":
				target = "u"
				change.Pending = name != "self"
				change.Announce = true
				if name == "promote" {
					change.Sources = []string{"e"}
					change.Promoted = []string{"v"}
				}
			case "other":
				change.Repair = true
				change.Pending = true
			case "announce":
				change.Announce = true
				change.Assets = map[string]string{"a": "u"}
			case "tournament":
				change.Tournament = []service.RemovalRoom{{Event: bson.M{"sourceId": "room"}}}
			case "child":
				change.ChildRooms = []dto.MemberOwner{{Kind: "group", ID: "g"}}
			}
			run := func(at, want int) int {
				db := data.fixture(t, at)
				a := eventAccessFor(db)
				code := publishRemoval(t.Context(), a.a.Roles().Outbox, redis.Client{}, chat.ChatState{}, a.user, "e", target, change)
				if code != want {
					t.Fatalf("%d status %d %s", at, code, operations(db))
				}
				return len(db.Commands)
			}
			n := run(0, 200)
			for i := 1; i <= n; i++ {
				run(i, 503)
			}
		})
	}
}

func TestReplaceMemberRoutes(t *testing.T) {
	for _, name := range []string{"asset", "scoped", "missing", "event", "invite", "remove", "group", "empty", "subEvent"} {
		t.Run(name, func(t *testing.T) {
			data := memberData("accepted")
			owner := eventOwner
			fields := `,"members":[]`
			switch name {
			case "asset":
				owner = assetOwner
			case "scoped":
				owner = assetOwner
				fields = `,"eventId":"e","subEventId":"s","members":[{"id":"r","userId":"v"}]`
			case "missing":
				owner = assetOwner
				fields = `,"eventId":"e"`
			case "event":
				fields = `,"members":[{"userId":"v","status":"accepted","role":"Member"}]`
			case "invite":
				delete(data, "activityMembers")
				fields = `,"members":[{"userId":"v","status":"pending","pendingSource":"admin","requestKind":"invite","invitedByUserId":"u"}]`
			case "group", "subEvent":
				owner = `{"ownerType":"` + name + `","ownerId":"e"}`
				data["activityMembers"] = []bson.M{{"userId": "u", "role": "Admin", "status": "accepted", "ownerType": name, "ownerId": "e"}}
				fields = `,"members":[{"userId":"u","role":"Admin","status":"accepted"}]`
			case "empty":
				delete(data, "activityMembers")
			}
			data.verify(t, "POST", replacePath, memberBody(owner, fields), 200, 0)
		})
	}
}

func TestMemberChatInvite(t *testing.T) {
	none := rows()
	steps := []bson.D{rows(bson.M{"userId": "u"}, bson.M{"userId": "v"}, bson.M{"userId": "w"})}
	for _, peer := range []string{"v", "w"} {
		steps = append(steps, none, none, bson.D{{Key: "ok", Value: 1}, {Key: "value", Value: bson.M{"actor": "u", "target": peer, "state": "complete", "change": bson.M{"requestedBy": "u", "status": "pending"}}}})
	}
	db := testdb.Offline(t, append(steps, rows(bson.M{"id": "group", "ownerUserId": "u", "memberIds": bson.A{"v", "w"}}))...)
	a := eventAccessFor(db)
	a.user["accountUserId"] = "u"
	w := a.request("POST", invitePath, memberBody(`{"ownerType":"chat","ownerId":"room"}`, `,"userIds":["v","w"]`))
	if w.Code != 200 || w.Body.Len() == 0 {
		t.Fatal(w.Code, operations(db))
	}
}
func TestFurtherMemberActions(t *testing.T) {
	for _, name := range []string{"expired", "due", "unchanged", "no status", "no key", "manual", "tournament", "join"} {
		t.Run(name, func(t *testing.T) {
			data := memberData("pending")
			member := data["activityMembers"][0]
			member["requestKind"] = "approval"
			body := memberAction(eventOwner, "v", "accept")
			switch name {
			case "expired", "due":
				item := bson.M{"itemId": "i", "sourceId": "e", "label": "price", "amount": 5.0, "status": "draft"}
				if name == "expired" {
					item["expiresAtIso"] = "2020-01-01T10:00:00Z"
				}
				data["eventCheckoutBasketItems"] = []bson.M{item}
			case "unchanged":
				member["status"] = "accepted"
			case "no status":
				body = memberAction(eventOwner, "v", "disqualify")
			case "no key":
				body = memberBody(assetOwner, "")
			case "manual":
				body = memberBody(assetOwner, `,"eventId":"e","subEventId":"s","action":"remove","targetUserId":"v","assetRequestId":"r"`)
				data["assets"][0]["requests"] = bson.A{bson.M{"id": "r", "userId": "v", "status": "accepted", "requestKind": "manual", "booking": bson.M{"eventId": "e", "subEventId": "s"}}}
			case "tournament":
				member["status"] = "accepted"
				body = memberAction(eventOwner, "v", "disqualify")
				data["tournamentRooms"] = []bson.M{{"sourceId": "room"}}
			case "join":
				member["userId"] = "u"
				member["requestKind"] = "invite"
				member["invitedByUserId"] = "host"
				data["activityMembers"] = append(data["activityMembers"], bson.M{"userId": "host", "role": "Admin", "status": "accepted"})
				body = memberAction(`{"ownerType":"group","ownerId":"g"}`, "u", "accept")
			}
			data.verify(t, "POST", actionPath, body, 200, 0)
		})
	}
}
func TestReplacementScope(t *testing.T) {
	checkRoutes(t, routeCase{replacePath, memberBody(`{"ownerType":"asset"}`, ""), 200, nil})
	for _, name := range []string{"no asset", "no management", "self", "refresh", "resources"} {
		t.Run(name, func(t *testing.T) {
			data := memberData("accepted")
			body := memberBody(eventOwner, `,"members":[]`)
			switch name {
			case "no asset":
				delete(data, "assets")
				delete(data, "activityMembers")
				body = memberBody(assetOwner, `,"members":[]`)
			case "no management":
				delete(data, "accessPolicyDefinitions")
				data["activityMembers"][0]["userId"] = "u"
				body = memberBody(eventOwner, `,"members":[{"userId":"u","role":"Member","status":"accepted"},{"userId":"v","role":"Member","status":"pending","pendingSource":"admin","requestKind":"invite","invitedByUserId":"u"}]`)
				data["events"][0]["creatorUserId"] = "other"
			case "self":
				data["events"][0]["creatorUserId"] = "other"
				data["activityMembers"][0]["userId"] = "u"
			case "refresh":
				delete(data, "activityMembers")
				body = memberBody(`{"ownerType":"subEvent","ownerId":"e:s"}`, `,"eventId":"e","subEventId":"s","members":[]`)
			case "resources":
				data["activityResources"] = []bson.M{{"ownerId": "e", "subEventId": "s", "assetAssignmentIds": bson.M{"Transport": bson.A{"a"}}}}
				data["activityMembers"][0]["ownerId"] = "a"
			}
			if name == "refresh" {
				data.verify(t, "POST", replacePath, body, 200, 0)
				return
			}
			data.verify(t, "POST", replacePath, body, 200)
		})
	}
}

func TestInviteWithoutRosterAccess(t *testing.T) {
	data := adminData()
	db := data.fixture(t, 0)
	respond := db.Respond
	policies := 0
	db.Respond = func(name string, body bson.M) bson.D {
		if body[name] == "accessPolicyDefinitions" {
			policies++
			if policies == 2 {
				return rows()
			}
		}
		return respond(name, body)
	}
	w := eventAccessFor(db).request("POST", invitePath, memberBody(eventOwner, `,"userIds":[]`))
	if w.Code != 200 || policies != 2 || !strings.Contains(w.Body.String(), `"members":[]`) {
		t.Fatal(w.Code, w.Body, operations(db))
	}
}
