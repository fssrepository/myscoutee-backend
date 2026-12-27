package service

import (
	"reflect"
	"testing"

	"github.com/fssrepository/myscoutee-base/server/go/domain/chat/api"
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

func TestNonEventChatPreservesStoredMembership(t *testing.T) {
	for _, channel := range []string{"contact", "supportCase", "appSupport", "groupSupport", "case", "campaign", "serviceEvent"} {
		t.Run(channel, func(t *testing.T) {
			records := []api.Chat{{ChannelType: channel, OwnerID: "event:stage:group", MemberIDs: []string{"a", "b"}}}
			if got, err := PresentPage(t.Context(), nil, records); err != nil || got != nil || !reflect.DeepEqual(records[0].MemberIDs, []string{"a", "b"}) {
				t.Fatalf("unexpected event data %v %v %v", records, got, err)
			}
			if members, err := Members(t.Context(), nil, &records[0], "accepted", 0, 10); members != nil || err != nil {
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
