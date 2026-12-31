package mapper

import (
	"math"
	"slices"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestEventCardUsesViewerSnapshotAndPaymentState(t *testing.T) {
	for _, tc := range []struct {
		name, explicit, roster, kind, reason, checkout, wantMember, wantReason string
		pricing                                                                bson.M
	}{
		{"accepted", "", "acceptedMemberUserIds", "approval", "", "succeeded", "accepted", "approval", nil},
		{"pending", "", "pendingMemberUserIds", "join", "", "pending", "pending", "payment", bson.M{"enabled": true}},
		{"price default", "", "pendingMemberUserIds", "join", "", "", "pending", "payment", bson.M{}},
		{"disabled", "", "pendingMemberUserIds", "join", "", "", "pending", "", bson.M{"enabled": false}},
		{"free", "", "pendingMemberUserIds", "join", "", "failed", "pending", "", nil},
		{"invited", "", "invitedMemberUserIds", "waitlist", "", "deleted", "invited", "waitlist", nil},
		{"explicit pending", "pending", "acceptedMemberUserIds", "join", "review", "", "pending", "review", nil},
		{"explicit accepted", "accepted", "invitedMemberUserIds", "payment", "", "", "accepted", "payment", nil},
		{"explicit invited", "invited", "pendingMemberUserIds", "", "", "", "invited", "", nil},
		{"other", "unknown", "admins", "", "", "unknown", "none", "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := bson.M{"capacityTotal": 2, "acceptedMembers": 2, "pendingMembers": 1, tc.roster: []string{"viewer", "viewer"}}
			c := MappingContext{Viewer: bson.M{"userId": " viewer "}, Snapshots: map[string]bson.M{"card": state}, Membership: map[string]string{"card": tc.explicit}, PendingKinds: map[string]string{"card": tc.kind}, PendingReasons: map[string]string{"card": tc.reason}, Checkout: map[string]string{"card": tc.checkout}, Avatars: map[string]string{"org": " portrait "}, Watched: map[string]bool{"card": true}}
			row := bson.M{"sourceId": "card", "parentEventId": "parent", "organizerUserId": "org", "creatorUserId": "other", "pricing": tc.pricing, "cancelledAtIso": "2027-01-01", "refundEligibleUserIds": bson.A{"viewer"}, "moderationStatus": "checked"}
			card, err := c.Event(row)
			if err != nil {
				t.Fatal(err)
			}
			if card.CurrentUserMembershipStatus != tc.wantMember || value(card.PendingReason) != tc.wantReason || value(card.OrganizerUserID) != "org" || card.CreatorAvatarURL != "portrait" || !card.Watched {
				t.Fatal(card)
			}
			if !card.Full || card.CapacityTotal != 2 || card.EventType != "slot" || !card.Cancelled || !card.CancellationRefundsPending || !card.CanCancelForFullRefund || value(card.ModerationStatus) != "checked" {
				t.Fatal(card)
			}
			if (tc.checkout == "unknown" && card.CheckoutResultState != nil) || (tc.checkout != "unknown" && value(card.CheckoutResultState) != tc.checkout) {
				t.Fatal(card.CheckoutResultState)
			}
		})
	}
}

func TestEventCardCapacityWithoutSnapshot(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		slots                     bson.A
		full, generated, wantFull bool
	}{
		{"roster", nil, false, false, true},
		{"full", bson.A{bson.M{"capacityTotal": 1, "acceptedMembers": 1}}, false, false, true},
		{"available", bson.A{bson.M{"capacityTotal": 2, "acceptedMembers": 1}}, false, false, false},
		{"unbounded", bson.A{bson.M{"capacityTotal": 0}}, false, false, false},
		{"generated", bson.A{bson.M{"capacityTotal": 2}}, false, true, true},
		{"already full", bson.A{bson.M{"capacityTotal": 2}}, true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := bson.M{"creatorUserId": "author", "acceptedMemberUserIds": bson.A{"one", "two", "one"}, "pendingMemberUserIds": bson.A{"three"}, "capacityTotal": 1, "full": tc.full, "generated": tc.generated, "slotsEnabled": tc.slots != nil, "upcomingSlots": tc.slots}
			card, err := (MappingContext{}).Event(row)
			if err != nil {
				t.Fatal(err)
			}
			if card.Full != tc.wantFull || card.CapacityTotal != 2 || card.PendingMembers != 1 || card.AcceptedMembers != 2 || !slices.Equal(card.AcceptedMemberUserIDs, []string{"one", "two"}) || value(card.OrganizerUserID) != "author" {
				t.Fatal(card)
			}
			if (card.NextSlot != nil) != (len(tc.slots) > 0) || card.CanCancelForFullRefund || card.CancellationRefundsPending {
				t.Fatal(card)
			}
		})
	}
}

func TestEventDetailIncludesPendingResourcesButOnlyOptionalMembers(t *testing.T) {
	row := bson.M{"title": " Weekend ", "inviter": " host ", "mode": " Tournament ", "locationCoordinates": bson.M{"latitude": 1.0}, "imageUrl": " poster ", "distanceKm": -2, "capacityMin": 2, "capacityMax": 10, "slotTemplates": bson.A{bson.M{"id": "a"}},
		"paymentDeadlineHours": 8, "paymentDeadlineEnabled": false, "rating": int32(1), "affinity": int64(2), "boost": 3.5,
		"subEvents": bson.A{"invalid", bson.M{"id": "a", "membersPending": 100, "carsPending": 2, "suppliesPending": 4, "groupsCount": 5, "runtimeKind": "private", "eventId": "private"}, bson.M{"optional": true, "membersPending": 3, "accommodationPending": 1}}}
	d, err := EventDetail(row, true, "active", true)
	if err != nil {
		t.Fatal(err)
	}
	if d.Title != "Weekend" || d.Type != "hosting" || d.Status != "active" || d.Mode != "Tournament" || d.Activity != 10 || d.LocationCoordinates != nil || value(d.Inviter) != "host" || value(d.DistanceKm) != 0 {
		t.Fatal(d)
	}
	if d.PaymentDeadlineHours != 8 || d.PaymentDeadlineEnabled || d.Boost != 3.5 || d.Rating != 1 || d.Affinity != 2 || !slices.Equal(d.ImageURLs, []string{"poster"}) || d.SlotTemplates[0].SubEventDefinitions == nil {
		t.Fatal(d)
	}
	if len(d.SubEvents) != 2 || d.SubEvents[0].Groups == nil || d.SubEvents[0].GroupsCount != nil || d.SubEvents[0].RuntimeKind != nil || d.SubEvents[0].EventID != nil {
		t.Fatal(d.SubEvents)
	}
	row["imageUrls"] = bson.A{"first", "second"}
	row["activity"] = 30
	row["mode"] = "mingle"
	row["locationCoordinates"] = bson.M{"latitude": 0.0, "longitude": 1.0}
	row["eventType"] = "custom"
	if got, err := EventDetail(row, false, "active", false); err != nil || got.Activity != 30 || got.Mode != "Mingle" || got.LocationCoordinates == nil || got.EventType != "custom" || !slices.Equal(got.ImageURLs, []string{"first", "second"}) {
		t.Fatal(got, err)
	}
	for _, bad := range []bson.M{{"pricing": make(chan bool)}, {"policies": "bad"}, {"subEvents": bson.A{bson.M{"id": 42}}}, {"subEvents": bson.A{bson.M{"id": make(chan int)}}}} {
		if card, err := (MappingContext{}).Event(bad); card != nil || err == nil {
			t.Fatal("mapped invalid event", card, err)
		}
	}
}

func TestEventCardSortsKnownDistancesAheadOfMissing(t *testing.T) {
	point := func(lon float64) bson.M {
		return bson.M{"locationCoordinates": bson.M{"latitude": 0.0, "longitude": lon}}
	}
	viewer, row := point(0), point(1)
	row["distanceKm"] = 2
	if got := SortDistance(viewer, row); got != 111195 {
		t.Fatal(got)
	}
	for _, tc := range []struct {
		distance any
		want     int
	}{
		{nil, math.MaxInt32}, {math.NaN(), math.MaxInt32}, {math.Inf(1), math.MaxInt32},
		{-3, 0}, {1.2346, 1235}, {int64(5), 5000}, {int32(3), 3000},
	} {
		d := bson.M{"distanceKm": tc.distance}
		if got := SortDistance(viewer, d); got != tc.want {
			t.Error(tc, got)
		}
		if v := ListNumber(d, "distanceKm"); math.IsInf(v, 0) || math.IsNaN(v) {
			t.Fatal(v)
		}
	}
}
