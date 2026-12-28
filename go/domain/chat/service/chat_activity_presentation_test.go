package service

import (
	"reflect"
	"testing"

	eventsDTO "github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"github.com/fssrepository/myscoutee-base/server/go/domain/chat/api"
	chats "github.com/fssrepository/myscoutee-base/server/go/domain/chat/service"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestEventChatContext(t *testing.T) {
	for _, tc := range []struct {
		name string
		chat api.Chat
		want chatOwnerParts
	}{
		{"main event", api.Chat{ChannelType: "mainEvent", OwnerID: " event "}, chatOwnerParts{kind: "event", event: "event"}},
		{"stage", api.Chat{ChannelType: "optionalSubEvent", OwnerID: "event:stage:2"}, chatOwnerParts{kind: "subEvent", event: "event", sub: "stage:2"}},
		{"stage only", api.Chat{ChannelType: "optionalSubEvent", EventID: "e", OwnerID: "s"}, chatOwnerParts{kind: "subEvent", event: "e", sub: "s"}},
		{"group", api.Chat{ChannelType: "groupSubEvent", OwnerID: " e : s : team : 2 "}, chatOwnerParts{"group", "e", "s", "team:2"}},
		{"explicit keys override owner", api.Chat{ChannelType: "groupSubEvent", OwnerID: "old:old:old", EventID: "new", SubEventID: "stage", GroupID: "group"}, chatOwnerParts{"group", "new", "stage", "group"}},
		{"legacy group", api.Chat{OwnerID: "e:s:g"}, chatOwnerParts{"group", "e", "s", "g"}},
		{"legacy stage", api.Chat{OwnerID: "e:s"}, chatOwnerParts{kind: "subEvent", event: "e", sub: "s"}},
		{"empty", api.Chat{}, chatOwnerParts{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ownerParts(&tc.chat); got != tc.want {
				t.Fatalf("owner: %+v", got)
			}
		})
	}
}

func TestEventChatLeaveUsesPageMembers(t *testing.T) {
	db := testdb.Offline(t, testdb.Rows("activityMembers",
		bson.M{"ownerId": "e", "userId": "host", "status": "accepted", "role": "Admin"},
		bson.M{"ownerId": "e", "userId": "guest", "status": "accepted", "role": "Member", "invitedByUserId": "host"},
		bson.M{"ownerId": "e", "userId": "invited", "status": "pending"}))
	var rooms []api.Chat
	for _, viewer := range []string{"host", "guest", "invited"} {
		rooms = append(rooms, api.Chat{ChatID: viewer, ChannelType: "mainEvent", OwnerID: "e", OwnerUserID: viewer})
	}
	rows, err := PresentPage(t.Context(), db.DB, rooms)
	if err != nil || len(db.Commands) != 1 || !rows["guest"].CanLeave || rows["host"].CanLeave || rows["invited"].CanLeave {
		t.Fatalf("leave actions %v, calls %d, err %v", rows, len(db.Commands), err)
	}
	if rooms[1].InvitedByUserID != "host" || rooms[0].InvitedByUserID != "" || rooms[2].InvitedByUserID != "" {
		t.Fatal("only the invited member can target their inviter")
	}
}

func TestLinkedChatUsesStoredRosterAndKeepsEventRequestsSeparate(t *testing.T) {
	db := testdb.Offline(t, testdb.Rows("activityMembers",
		bson.M{"ownerId": "e", "userId": "event-member", "status": "accepted"},
		bson.M{"ownerId": "e", "userId": "guest", "status": "pending"}))
	records := []api.Chat{{ChatID: "room", ChannelType: "mainEvent", OwnerID: "e", OwnerUserID: "host", MemberIDs: []string{"host", "member"}}}
	details, err := PresentPage(t.Context(), db.DB, records)
	if err != nil || !reflect.DeepEqual(records[0].MemberIDs, []string{"host", "member"}) {
		t.Fatalf("chat roster changed during presentation: %v, %v", records[0].MemberIDs, err)
	}
	if got := details["room"].Metrics["members"]; !reflect.DeepEqual(got, metricBucket(2, 1, 0, 0)) {
		t.Fatalf("member counters: %v", got)
	}
	for _, channel := range []string{"mainEvent", "optionalSubEvent", "groupSubEvent"} {
		row := api.Chat{ChannelType: channel, OwnerID: "e"}
		page, err := Members(t.Context(), db.DB, &row, nil, "accepted", chats.PageQuery{Limit: 10})
		if page != nil || err != nil || len(db.Commands) != 1 {
			t.Fatalf("%s should use the Base chat roster without another event read", channel)
		}
	}
	pending := testdb.Offline(t, bson.D{{Key: "ok", Value: 1}, {Key: "values", Value: bson.A{"hidden"}}}, testdb.Rows("activityMembers", bson.M{"userId": "guest"}))
	page, err := Members(t.Context(), pending.DB, &records[0], bson.M{"userId": "host", "blockedUserIds": bson.A{"blocked"}}, "pending", chats.PageQuery{Limit: 10})
	if err != nil || page == nil || page.Total != 1 || !reflect.DeepEqual(page.IDs, []string{"guest"}) ||
		pending.Commands[1].Lookup("filter", "userId", "$nin", "0").StringValue() != "hidden" || pending.Commands[1].Lookup("filter", "userId", "$nin", "1").StringValue() != "blocked" || pending.Commands[1].Lookup("filter", "status").StringValue() != "pending" {
		t.Fatalf("pending invitations: %v, %v", page, err)
	}
}

func TestNonEventChatPreservesStoredMembership(t *testing.T) {
	for _, channel := range []string{"contact", "supportCase", "appSupport", "groupSupport", "case", "campaign", "serviceEvent"} {
		t.Run(channel, func(t *testing.T) {
			records := []api.Chat{{ChannelType: channel, OwnerID: "event:stage:group", MemberIDs: []string{"a", "b"}}}
			if got, err := PresentPage(t.Context(), nil, records); err != nil || got != nil || !reflect.DeepEqual(records[0].MemberIDs, []string{"a", "b"}) {
				t.Fatalf("unexpected event data %v %v %v", records, got, err)
			}
			if members, err := Members(t.Context(), nil, &records[0], nil, "accepted", chats.PageQuery{Limit: 10}); members != nil || err != nil {
				t.Fatalf("event members: %v %v", members, err)
			}
		})
	}
}

func TestGroupNavigationUsesViewerEventAndMemberCounts(t *testing.T) {
	stage := bson.M{"id": "s", "groups": bson.A{
		bson.M{"id": "unrelated"},
		bson.M{"id": "g", "name": "Group 1", "source": "manual", "capacityMin": 2, "capacityMax": 10},
	}}
	d := activityData{events: map[[2]string]bson.M{
		{"", "e"}:       {"title": "Default", "creatorUserId": "creator", "admins": bson.A{"admin"}, "subEvents": bson.A{stage}},
		{"viewer", "e"}: {"title": "Personal", "creatorUserId": "other", "pendingMembers": 3, "subEvents": bson.A{stage}},
	}}
	for _, tc := range []struct{ viewer, title, target string }{
		{"viewer", "Personal", "events"}, {"creator", "Default", "hosting"}, {"admin", "Default", "hosting"}, {"other", "Default", "events"},
	} {
		t.Run(tc.viewer, func(t *testing.T) {
			chat := api.Chat{ChannelType: "groupSubEvent", OwnerID: "e:s:g", OwnerUserID: tc.viewer}
			ctx, err := d.navigation(&chat, ownerParts(&chat), 4, 2)
			if err != nil || ctx["eventId"] != "e" || ctx["eventTitle"] != tc.title || ctx["eventTarget"] != tc.target {
				t.Fatalf("event %v %v", ctx, err)
			}
			want := bson.M{"id": "g", "name": "Group 1", "source": "manual", "accepted": 4, "pending": 2, "capacityMin": 2, "capacityMax": 10}
			if !reflect.DeepEqual(ctx["group"], want) {
				t.Fatalf("group %v", ctx["group"])
			}
		})
	}
	for _, key := range []chatOwnerParts{{kind: "event", event: "e"}, {kind: "subEvent", event: "e", sub: "missing"}, {kind: "group"}} {
		if got, err := d.navigation(&api.Chat{}, key, 0, 0); got != nil || err != nil {
			t.Fatalf("spurious navigation: %v %v", got, err)
		}
	}
}

func TestActivityMetricsScopeRequestsAndCountSupplyQuantities(t *testing.T) {
	request := func(id, status, event, sub string) bson.M {
		return bson.M{"id": id, "status": status, "booking": bson.M{"eventId": event, "subEventId": sub}}
	}
	bus := bson.M{"capacityTotal": 9, "requests": bson.A{
		request("a", "pending", "e", "s"), request("a", "accepted", "e", "s"), request("a", "pending", "e", "s"),
		request("b", "pending", "e", "s"), request("c", "accepted", "e", "s2"), request("d", "accepted", "e2", "s"),
		request("ignored", "declined", "e", "s"), request("", "pending", "e", "s"),
	}}
	row := bson.M{"recordId": "res", "assetOwnerUserId": "viewer", "ownerId": "e", "subEventId": "s",
		"assetAssignmentIds": bson.M{"Transport": bson.A{"bus"}},
		"assetSettingsByType": bson.M{
			"Transport": bson.M{"bus": bson.M{"capacityMin": 1}},
			"Supplies":  bson.M{"water": bson.M{"capacityMax": 4}},
		},
		"supplyContributionEntriesByAssetId": bson.M{"water": bson.A{bson.M{"quantity": 2}, bson.M{"quantity": 3}}},
	}
	d := activityData{
		assets: map[[2]string]bson.M{{"viewer", "bus"}: bus, {"other", "bus"}: {"capacityTotal": 99}},
		resources: map[metricKey][]bson.M{
			{"viewer", "e", "s"}: {row}, {"viewer", "e:s", "s"}: {row},
			{"other", "e", "s"}: {{"recordId": "other", "assetAssignmentIds": bson.M{"Transport": bson.A{"bus"}}}},
		},
		stages: map[[2]string]bson.M{{"e", "s"}: {"groupsCount": 3}},
	}
	chat := api.Chat{ChannelType: "optionalSubEvent", OwnerID: "e:s", OwnerUserID: "viewer"}
	got := d.metrics(&chat, ownerParts(&chat), 3, 2)
	if got["pendingTotal"] != 3 || got["groupsCount"] != 3 ||
		!reflect.DeepEqual(got["transport"], bson.M{"accepted": 1, "pending": 1, "capacityMin": 1, "capacityMax": 9}) ||
		!reflect.DeepEqual(got["supplies"], bson.M{"accepted": 5, "pending": 0, "capacityMin": 0, "capacityMax": 5}) {
		t.Fatalf("scoped metrics: %v", got)
	}
	group := api.Chat{ChannelType: "groupSubEvent", OwnerID: "e:s:g", OwnerUserID: "viewer"}
	if got := d.metrics(&group, ownerParts(&group), 2, 1); got["pendingTotal"] != 1 || got["transport"].(bson.M)["capacityMax"] != 0 {
		t.Fatalf("group inherited sibling requests: %v", got)
	}
}

func TestEventChatStatusDoesNotCreateAMissingRoom(t *testing.T) {
	db := testdb.Offline(t, testdb.Rows("chats"))
	c := chats.Chats{Directory: chats.Directory{DB: db.DB}}
	if err := SyncExistingEventChat(t.Context(), c, bson.M{"sourceId": "event"}, []string{"host"}); err != nil || len(db.Commands) != 1 {
		t.Fatalf("unexpected room creation: %v, %v", err, db.Commands)
	}
}

func TestEventChatReinstatementUsesTheActivePreviewAndOriginalKey(t *testing.T) {
	db := testdb.Offline(t, testdb.Rows("chats",
		bson.M{"_id": "host-key", "id": "room", "ownerUserId": "host", "lastMessage": "missed", "dateIso": "2026-03-10"},
		bson.M{"_id": "guest-key", "id": "room", "ownerUserId": "guest", "archivedAtIso": "2026-03-08", "lastMessage": "old"},
	), testdb.Written(2))
	c := chats.Chats{Directory: chats.Directory{DB: db.DB}}
	added, err := SyncPublishedMainEventChat(t.Context(), c, bson.M{"sourceId": "event"}, []string{"host", "guest"})
	if err != nil || !reflect.DeepEqual(added, []string{"guest"}) {
		t.Fatalf("unexpected returning members: %v, %v", added, err)
	}
	filter := db.Commands[0].Lookup("filter").Document()
	if filter.Lookup("ownerId").StringValue() != "event" || filter.Lookup("channelType").StringValue() != "mainEvent" {
		t.Fatalf("incorrect room lookup: %v", filter)
	}
	guest := db.Commands[1].Lookup("updates", "0").Document()
	if guest.Lookup("q", "_id").StringValue() != "guest-key" ||
		guest.Lookup("u", "$setOnInsert", "id").StringValue() != "room" ||
		guest.Lookup("u", "$set", "ownerId").StringValue() != "event" ||
		guest.Lookup("u", "$set", "lastMessage").StringValue() != "missed" ||
		guest.Lookup("u", "$unset", "archivedAtIso").Type == 0 {
		t.Fatalf("incorrect reactivation: %v", guest)
	}
}

func TestLeaveActivityRoomIsScopedAndIdempotent(t *testing.T) {
	for _, kind := range []string{"subEvent", "group"} {
		room := bson.M{"_id": "copy", "id": "room", "ownerUserId": "me", "unread": 2, "channelType": Channels[kind]}
		db := testdb.Offline(t, testdb.Rows("chats", room), testdb.Written(1),
			bson.D{{Key: "ok", Value: 1}, {Key: "value", Value: room}}, testdb.Written(1), testdb.Rows("chats"))
		c := chats.Chats{Directory: chats.Directory{DB: db.DB}, Presentation: chats.Presentation{Channels: Channels}}
		for range 2 {
			if err := LeaveActivityRooms(t.Context(), c, []eventsDTO.MemberOwner{{Kind: kind, ID: "stage"}}, "me", "now"); err != nil {
				t.Fatal(err)
			}
		}
		filter := db.Commands[0].Lookup("filter").Document()
		if len(db.Commands) != 5 || filter.Lookup("$or", "0", "ownerId").StringValue() != "stage" ||
			filter.Lookup("$or", "0", "channelType").StringValue() != Channels[kind] || filter.Lookup("ownerUserId").StringValue() != "me" ||
			db.Commands[1].Lookup("updates", "0", "q", "id").StringValue() != "room" ||
			db.Commands[3].Lookup("updates", "0", "u", "$inc", "activities.chat."+kind).AsInt64() != -2 {
			t.Fatalf("%s: wrong owner or repeated counter update: %v", kind, db.Commands)
		}
	}
}

func TestJoinActivityRoomOnlyAddsMissingCopies(t *testing.T) {
	room := bson.M{"_id": "existing", "id": "room", "ownerId": "stage", "channelType": "optionalSubEvent", "ownerUserId": "peer", "memberIds": bson.A{"peer"}, "lastMessage": "welcome", "unread": 4}
	db := testdb.Offline(t, testdb.Rows("chats", room), testdb.Written(1), testdb.Written(1), testdb.Rows("chats", room), testdb.Rows("chats"))
	c := chats.Chats{Directory: chats.Directory{DB: db.DB}}
	for _, id := range []string{"guest", "peer", "other"} {
		if err := JoinActivityRooms(t.Context(), c, []eventsDTO.MemberOwner{{Kind: "subEvent", ID: "stage"}}, id); err != nil {
			t.Fatal(err)
		}
	}
	add := db.Commands[2].Lookup("updates", "0", "u", "$setOnInsert").Document()
	if len(db.Commands) != 5 || add.Lookup("ownerUserId").StringValue() != "guest" || add.Lookup("unread").AsInt64() != 0 || add.Lookup("lastMessage").StringValue() != "welcome" || add.Lookup("memberIds", "1").StringValue() != "guest" {
		t.Fatal(db.Commands)
	}
}
