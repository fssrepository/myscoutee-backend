package controller

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	shared "github.com/fssrepository/myscoutee-backend/go/common/dto"
	"github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestSyncEventRequiresOriginalBookingSlot(t *testing.T) {
	booked := bson.M{"slotSourceId": "slot"}
	slot := &shared.EventSlotOccurrence{ID: new(" slot ")}
	for _, tc := range []struct {
		name    string
		payment bson.M
		next    *shared.EventSlotOccurrence
		want    bool
	}{
		{"same slot on retry", booked, slot, true},
		{"missing slot id", bson.M{}, &shared.EventSlotOccurrence{}, true},
		{"omitted slot", booked, nil, false},
		{"other slot", booked, &shared.EventSlotOccurrence{ID: new("other")}, false},
		{"added slot", bson.M{}, slot, false},
		{"event without slots", bson.M{}, nil, true},
		{"unknown session", nil, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := matchesBookingSlot(tc.payment, &dto.EventSyncRequest{NextSlot: tc.next}); got != tc.want {
				t.Fatalf("slot matches = %t, want %t", got, tc.want)
			}
		})
	}
}

func TestEventCardDetail(t *testing.T) {
	const query = "/detail?userId=other&eventId=trip&view=card"
	run := func(t *testing.T, url string, responses ...bson.D) (*testdb.Mock, *httptest.ResponseRecorder) {
		t.Helper()
		db := testdb.Offline(t, responses...)
		actor := eventAccessFor(db)
		actor.user = bson.M{"userId": "viewer", "workspaceGroupId": "group", "blockedUserIds": bson.A{"blocked"}}
		return db, actor.request("GET", url, "")
	}
	children := func(ids ...any) bson.D {
		return bson.D{{Key: "ok", Value: 1}, {Key: "values", Value: append(bson.A{}, ids...)}}
	}
	row := bson.M{"sourceId": "trip", "ownerUserId": "host", "creatorUserId": "host", "title": "Weekend", "status": "A"}
	t.Run("personal precedes explore and is scoped to the signed in viewer", func(t *testing.T) {
		member := bson.M{"ownerId": "trip", "userId": "viewer", "role": "Member", "status": "accepted"}
		db, w := run(t, query, testdb.Rows("events", row), children(), testdb.Rows("activityMembers", member), testdb.Rows("activityMembers", member))
		var got dto.Event
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.ID == nil || *got.ID != "trip" || got.UserID == nil || *got.UserID != "viewer" || got.CurrentUserMembershipStatus != "accepted" {
			t.Fatal(w.Code, w.Body.String())
		}
		if len(db.Commands) != 4 || db.Commands[0].Lookup("filter", "sourceId").StringValue() != "trip" || db.Commands[0].Lookup("filter", "workspaceGroupId").StringValue() != "group" ||
			db.Commands[1].Lookup("query", "parentEventId").StringValue() != "trip" || db.Commands[2].Lookup("filter", "userId").StringValue() != "viewer" {
			t.Fatal(db.Commands)
		}
	})
	t.Run("slot participant sees the parent", func(t *testing.T) {
		db, w := run(t, query, testdb.Rows("events", row), children("child"), testdb.Rows("activityMembers", bson.M{"ownerId": "child", "status": "accepted"}), testdb.Rows("activityMembers"))
		var got dto.Event
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.UserID == nil || *got.UserID != "viewer" || db.Commands[2].Lookup("filter", "ownerId", "$in").Array().Index(0).StringValue() != "child" {
			t.Fatal(w.Code, w.Body.String(), db.Commands)
		}
	})
	t.Run("explore keeps watch and checkout state", func(t *testing.T) {
		db, w := run(t, query, testdb.Rows("events", row), children(), testdb.Rows("activityMembers"),
			testdb.Rows("basket", bson.M{"sourceId": "trip", "resultState": "pending", "status": "waiting"}), testdb.Rows("users"), testdb.Rows("watches", bson.M{"eventId": "trip"}))
		var got dto.Event
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || !got.Watched || got.CheckoutResultState == nil || *got.CheckoutResultState != "pending" || got.PendingReason == nil || *got.PendingReason != "waitlist" {
			t.Fatal(w.Code, w.Body.String(), db.Commands)
		}
		if len(db.Commands) != 6 || db.Commands[5].Lookup("filter", "eventId", "$in").Array().Index(0).StringValue() != "trip" {
			t.Fatal(db.Commands)
		}
	})
	for _, tc := range []struct {
		name, url string
		code      int
		responses []bson.D
	}{
		{"missing parameter", "/detail?view=card&eventId=trip", 400, nil},
		{"empty ID", "/detail?userId=u&eventId=%20&view=card", 200, nil},
		{"unavailable", query, 200, []bson.D{testdb.Rows("events")}},
		{"normal detail keeps the old not found response", strings.TrimSuffix(query, "&view=card"), 404, []bson.D{testdb.Rows("events")}},
		{"storage failure", query, 503, []bson.D{testdb.Failure()}},
		{"managed but no personal row", query, 200, []bson.D{rows(bson.M{"sourceId": "trip", "admins": bson.A{"viewer"}, "ownerUserId": "host", "creatorUserId": "host", "status": "A"}), children(), rows(), rows(), rows(), rows()}},
		{"slot is not a root", query, 200, []bson.D{rows(bson.M{"sourceId": "trip", "eventType": "slot"})}},
		{"blocked creator", query, 200, []bson.D{testdb.Rows("events", bson.M{"sourceId": "trip", "creatorUserId": "blocked", "status": "A"}), children(), testdb.Rows("activityMembers"), testdb.Rows("basket")}},
		{"invitation only", query, 200, []bson.D{testdb.Rows("events", bson.M{"sourceId": "trip", "creatorUserId": "host", "status": "A", "visibility": "Invitation only"}), children(), testdb.Rows("activityMembers"), testdb.Rows("basket"), testdb.Rows("users")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, w := run(t, tc.url, tc.responses...)
			if w.Code != tc.code || tc.code == 200 && strings.TrimSpace(w.Body.String()) != "null" {
				t.Fatal(w.Code, w.Body.String())
			}
		})
	}

	t.Run("rejects a missing actor", func(t *testing.T) {
		db := testdb.Offline(t)
		actor := eventAccessFor(db)
		actor.user = bson.M{}
		w := actor.request("GET", query, "")
		if w.Code != 200 || strings.TrimSpace(w.Body.String()) != "null" || len(db.Commands) != 0 {
			t.Fatal(w.Code, w.Body.String(), db.Commands)
		}
	})
	t.Run("reports each storage failure", func(t *testing.T) {
		personal := routeData{"events": {{"sourceId": "trip", "ownerUserId": "u", "creatorUserId": "u", "admins": bson.A{"u"}, "status": "A"}}}
		personal.verify(t, "GET", query, "", 200, 0)
		friends := routeData{"events": {{"sourceId": "trip", "creatorUserId": "host", "visibility": "Friends only", "status": "A"}}, "userFriendships": {{"_id": "pair"}}}
		friends.verify(t, "GET", query, "", 200, 0)
	})
}

func TestExploreWithViewerBaskets(t *testing.T) {
	data := eventData()
	data["events"][0]["creatorUserId"] = "other"
	data["eventCheckoutBasketItems"] = []bson.M{{"sourceId": "e", "itemId": "x", "status": "waiting", "resultState": "pending", "label": "Ticket"}}
	const body = `{"userId":"other","limit":10}`
	db := data.fixture(t, 0)
	w := eventAccessFor(db).request("POST", "/explore", body)
	var page struct{ Records []dto.Event }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &page) != nil || len(page.Records) != 1 || page.Records[0].CheckoutBasket == nil || page.Records[0].CheckoutBasket.UserID != "u" {
		t.Fatal(w.Code, w.Body.String())
	}
	w = eventAccessFor(data.fixture(t, len(db.Commands))).request("POST", "/explore", body)
	page.Records = nil
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &page) != nil || len(page.Records) != 1 || page.Records[0].CheckoutBasket != nil {
		t.Fatal(w.Code, w.Body.String())
	}
}
