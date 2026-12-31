package service

import (
	"github.com/fssrepository/myscoutee-backend/go/domain/chat/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"testing"
)

func chatResult(row bson.M) bson.D { return bson.D{{Key: "ok", Value: 1}, {Key: "value", Value: row}} }
func roomCopy(id, owner string) bson.M {
	return bson.M{"_id": id + "-" + owner, "id": id, "ownerUserId": owner, "memberIds": bson.A{"me", "host"}}
}

func TestOwnerChatsCheckTargetsAndReuseRoomState(t *testing.T) {
	me := bson.M{"userId": "me"}
	event := testdb.Rows("events", bson.M{"title": "Event", "creatorUserId": "host", "subEvents": bson.A{bson.M{"id": "other"}, bson.M{"id": "s", "startAt": "today", "endAt": "tomorrow"}}})
	asset := testdb.Rows("assets", bson.M{"ownerUserId": "host"})
	profile := testdb.Rows("users", bson.M{"userId": "host", "initials": "AB"})
	empty := testdb.Rows("chats")
	fail, write := testdb.Failure(), testdb.Written(1)
	eq := dto.ServiceRequest{ServiceContext: "event", EventID: "e"}
	aq := dto.ServiceRequest{ServiceContext: "asset", EventID: "e", SubEventID: "s", AssetID: "a"}
	const id = "c-service-event-e-me"
	const aid = "c-service-asset-a-s-me"
	existing := roomCopy(id, "me")
	existing["title"] = "Original"
	existing["avatar"] = "AB"
	own := testdb.Rows("chats", existing)
	stale := roomCopy(id, "former")
	stale["unread"] = 2
	old := testdb.Rows("chats", stale, existing)
	count := testdb.Rows("chatMessages", bson.M{"n": int64(4)})
	for _, tc := range []struct {
		name  string
		user  bson.M
		q     dto.ServiceRequest
		code  int
		steps []bson.D
	}{
		{"no actor", nil, eq, 401, nil}, {"unknown", me, dto.ServiceRequest{}, 400, nil}, {"empty event", me, dto.ServiceRequest{ServiceContext: "event"}, 400, nil},
		{"event lookup", me, eq, 503, []bson.D{fail}}, {"absent", me, eq, 404, []bson.D{testdb.Rows("events")}},
		{"missing stage", me, dto.ServiceRequest{ServiceContext: "asset", EventID: "e"}, 400, []bson.D{event}},
		{"missing asset id", me, dto.ServiceRequest{ServiceContext: "asset", EventID: "e", SubEventID: "s"}, 400, []bson.D{event}},
		{"asset lookup", me, aq, 503, []bson.D{event, fail}}, {"no asset", me, aq, 404, []bson.D{event, testdb.Rows("assets")}},
		{"profile lookup", me, eq, 503, []bson.D{event, fail}}, {"no owner", me, eq, 404, []bson.D{event, testdb.Rows("users")}},
		{"wrong target", me, dto.ServiceRequest{ServiceContext: "event", EventID: "e", TargetUserID: "other"}, 403, []bson.D{event, profile}},
		{"self", bson.M{"userId": "host"}, eq, 400, []bson.D{event, profile}},
		{"existing lookup", me, dto.ServiceRequest{ServiceContext: "event", EventID: "e", TargetUserID: "host"}, 503, []bson.D{event, profile, fail}},
		{"count", me, eq, 503, []bson.D{event, profile, own, fail}},
		{"write", me, eq, 503, []bson.D{event, profile, empty, fail}},
		{"cleanup", me, eq, 503, []bson.D{event, profile, old, count, write, fail}},
		{"counter", me, eq, 503, []bson.D{event, profile, old, count, write, chatResult(stale), fail}},
		{"counter adjusted", me, eq, 200, []bson.D{event, profile, old, count, write, chatResult(stale), write, own, profile}},
		{"changed roster", me, eq, 503, []bson.D{event, profile, testdb.Rows("chats", bson.M{"ownerUserId": "me"}), fail}},
		{"existing", me, eq, 200, []bson.D{event, profile, old, count, write, chatResult(nil), own, profile}},
		{"new asset", me, aq, 200, []bson.D{event, asset, profile, empty, write, write, testdb.Rows("chats", roomCopy(aid, "me")), profile}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, db := chatFixture(t, tc.user, tc.steps...)
			result, status := EnsureServiceChat(t.Context(), c, tc.q)
			if status != tc.code || len(db.Commands) != len(tc.steps) {
				t.Fatal(status, result, db.Commands)
			}
			switch tc.name {
			case "existing":
				insert := db.Commands[4].Lookup("updates", "0", "u", "$setOnInsert").Document()
				if insert.Lookup("unread").AsInt64() != 4 || insert.Lookup("title").StringValue() != "Original" || result["id"] != id {
					t.Fatal(insert, result)
				}
			case "new asset":
				u := db.Commands[4].Lookup("updates", "0", "u").Document()
				if u.Lookup("$set", "contextStartAtIso").StringValue() != "today" || u.Lookup("$set", "contextEndAtIso").StringValue() != "tomorrow" || result["id"] != aid {
					t.Fatal(u, result)
				}
			}
		})
	}
}

func TestCampaignAndGroupSupportChatOwnership(t *testing.T) {
	user := bson.M{"userId": "me", "workspaceGroupId": "g"}
	campaign := dto.ServiceRequest{ServiceContext: "campaign", CampaignID: "id"}
	announcement := dto.ServiceRequest{ServiceContext: "groupSupport", AnnouncementID: "id"}
	active := testdb.Rows("campaigns", bson.M{"ownerUserId": "host"})
	rated := testdb.Rows("userRates", bson.M{"n": 1})
	post := testdb.Rows("communityAnnouncements", bson.M{"communityId": "g", "status": "published"})
	live := testdb.Rows("communityGroups", bson.M{"ownerUserId": "host", "name": "Group"})
	joined := bson.M{"userId": "me"}
	roster := testdb.Rows("activityMembers", joined, bson.M{"userId": "host", "role": "Admin"}, joined)
	admin := testdb.Rows("users", bson.M{"userId": "group:g:host"})
	fail, write := testdb.Failure(), testdb.Written(1)
	empty := testdb.Rows("chats")
	for _, tc := range []struct {
		name  string
		u     bson.M
		q     dto.ServiceRequest
		code  int
		steps []bson.D
	}{
		{"campaign lookup", user, campaign, 503, []bson.D{fail}}, {"missing", user, campaign, 404, []bson.D{testdb.Rows("campaigns")}},
		{"no rating", user, campaign, 403, []bson.D{active, testdb.Rows("userRates")}},
		{"sync", user, campaign, 503, []bson.D{active, rated, fail}},
		{"campaign", user, campaign, 200, []bson.D{active, rated, empty, write, testdb.Rows("chats", roomCopy("c-campaign-id-me", "me")), admin}},
		{"post lookup", user, announcement, 503, []bson.D{fail}}, {"missing post", user, announcement, 404, []bson.D{testdb.Rows("communityAnnouncements")}},
		{"personal", bson.M{"userId": "me"}, announcement, 404, []bson.D{post}},
		{"draft", user, announcement, 404, []bson.D{testdb.Rows("communityAnnouncements", bson.M{"status": "draft"})}},
		{"foreign", user, announcement, 404, []bson.D{testdb.Rows("communityAnnouncements", bson.M{"status": "published", "communityId": "other"})}},
		{"group lookup", user, announcement, 503, []bson.D{post, fail}}, {"removed", user, announcement, 403, []bson.D{post, testdb.Rows("communityGroups")}},
		{"roster lookup", user, announcement, 503, []bson.D{post, live, fail}}, {"not joined", user, announcement, 403, []bson.D{post, live, testdb.Rows("activityMembers")}},
		{"not managed", user, announcement, 409, []bson.D{post, live, testdb.Rows("activityMembers", joined, bson.M{"userId": "host", "role": "Member"})}},
		{"self support", bson.M{"userId": "group:g:host", "accountUserId": "me", "workspaceGroupId": "g"}, announcement, 409, []bson.D{post, live, roster}},
		{"admin lookup", user, announcement, 503, []bson.D{post, live, roster, fail}}, {"no profile", user, announcement, 409, []bson.D{post, live, roster, testdb.Rows("users")}},
		{"write", user, announcement, 503, []bson.D{post, live, roster, admin, empty, fail}},
		{"group", user, announcement, 200, []bson.D{post, live, roster, admin, empty, write, testdb.Rows("chats", roomCopy("c-moderation-group-me", "me")), admin}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, db := chatFixture(t, tc.u, tc.steps...)
			item, status := EnsureServiceChat(t.Context(), c, tc.q)
			if status != tc.code || len(db.Commands) != len(tc.steps) {
				t.Fatal(status, item, db.Commands)
			}
			if tc.name == "group" && item["id"] != "c-moderation-group-me" || tc.name == "campaign" && item["id"] != "c-campaign-id-me" {
				t.Fatal(item)
			}
		})
	}
}

func TestCaseChatSyncSeparatesOfferAndUserProfiles(t *testing.T) {
	user := bson.M{"userId": "me", "workspaceGroupId": "myscoutee-community"}
	item := testdb.Rows("serviceCases", bson.M{"baseGroupId": "myscoutee-community", "participantAccountIds": bson.A{"me", "peer", "missing", "invited"}, "memberStates": bson.M{"invited": "pending"}, "title": "Case", "offers": bson.A{bson.M{}, bson.M{"id": "o", "currency": "EUR", "amount": 2}}})
	profiles := testdb.Rows("users", bson.M{"accountUserId": "me", "userId": "me"}, bson.M{"accountUserId": "me", "userId": "duplicate"}, bson.M{"accountUserId": "invited", "userId": "pending"}, bson.M{"accountUserId": "peer", "userId": "peer"})
	empty := testdb.Rows("chats")
	room := testdb.Rows("chats", roomCopy("c-case-c", "me"))
	offer := testdb.Rows("chats", roomCopy("c-case-offer-c-o", "me"))
	fail, write := testdb.Failure(), testdb.Written(1)
	for _, tc := range []struct {
		name, offer string
		profile     bson.M
		code        int
		steps       []bson.D
	}{
		{"wrong group", "", bson.M{"userId": "me"}, 404, nil},
		{"read", "", user, 503, []bson.D{fail}}, {"removed", "", user, 404, []bson.D{testdb.Rows("serviceCases")}},
		{"unknown offer", "missing", user, 404, []bson.D{item}},
		{"profile lookup", "", user, 503, []bson.D{item, fail}},
		{"main room failure", "", user, 503, []bson.D{item, profiles, fail}},
		{"offer failure", "o", user, 503, []bson.D{item, profiles, empty, write, fail}},
		{"no profiles", "", user, 404, []bson.D{item, testdb.Rows("users"), empty, empty, empty}},
		{"main", "", user, 200, []bson.D{item, profiles, room, write, empty, write, room, profiles}},
		{"offer", "o", user, 200, []bson.D{item, profiles, room, write, empty, write, offer, profiles}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, db := chatFixture(t, tc.profile, tc.steps...)
			result, status := EnsureServiceChat(t.Context(), c, dto.ServiceRequest{ServiceContext: "case", CaseID: "c", CaseOfferID: tc.offer})
			if status != tc.code || len(db.Commands) != len(tc.steps) {
				t.Fatal(status, result, db.Commands)
			}
			if tc.code == 200 {
				set := db.Commands[5].Lookup("updates", "0", "u", "$set").Document()
				if set.Lookup("title").StringValue() != "Case · 2 EUR" || set.Lookup("memberIds", "1").StringValue() != "peer" || !set.Lookup("memberIds", "2").IsZero() || tc.offer != "" && result["id"] != "c-case-offer-c-o" {
					t.Fatal(set, result)
				}
			}
		})
	}
}

func TestOwnerChatRefreshUpdatesOnlyMutableFields(t *testing.T) {
	for _, tc := range []struct{ avatar, start, end string }{{"old", "", ""}, {"AB", "old", ""}, {"AB", "", "old"}} {
		record := roomCopy("chat", "me")
		record["avatar"] = tc.avatar
		record["contextStartAtIso"] = tc.start
		record["contextEndAtIso"] = tc.end
		c, db := chatFixture(t, bson.M{"userId": "me"}, testdb.Rows("events", bson.M{"creatorUserId": "host"}), testdb.Rows("users", bson.M{"userId": "host", "initials": "AB"}), testdb.Rows("chats", record), testdb.Failure())
		if _, status := EnsureServiceChat(t.Context(), c, dto.ServiceRequest{ServiceContext: "event", EventID: "e"}); status != 503 {
			t.Fatal(status)
		}
		update := db.Commands[3].Lookup("updates", "0", "u").Document()
		if update.Lookup("$inc", "revision").AsInt64() != 1 || !update.Lookup("$set", "lastMessage").IsZero() {
			t.Fatal(update)
		}
	}
}
