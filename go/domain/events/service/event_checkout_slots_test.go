package service

import (
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestCheckoutParent(t *testing.T) {
	fail, none := testdb.Failure(), eventRows()
	child := eventRows(bson.M{"sourceId": "s", "parentEventId": "e"})
	parent := eventRows(bson.M{"sourceId": "e", "status": "D", "subEventsEnabled": false}, bson.M{"sourceId": "e", "ownerUserId": "u", "creatorUserId": "u", "admins": bson.A{"u"}, "slotsEnabled": true}, bson.M{"sourceId": "e"})
	other := eventRows(bson.M{"workspaceGroupId": "different"})
	u := bson.M{"userId": "u"}
	for _, tc := range []struct {
		name, id string
		viewer   bson.M
		checkout bool
		steps    []bson.D
		fail     bool
		want     string
	}{
		{"empty", "", u, true, nil, false, ""}, {"anonymous", "e", nil, true, nil, false, ""},
		{"read", "e", u, true, []bson.D{fail}, true, ""}, {"absent", "e", u, true, []bson.D{none}, false, ""}, {"other", "e", u, true, []bson.D{other}, false, ""},
		{"refresh", "s", u, true, []bson.D{child, fail}, true, ""}, {"parent", "s", u, true, []bson.D{child, none, fail}, true, ""},
		{"cross workspace", "s", u, true, []bson.D{child, none, other}, false, ""},
		{"fallback", "e", u, true, []bson.D{parent, none, none}, false, "e"},
		{"slot", "s", u, true, []bson.D{child, none, parent}, false, "e"},
		{"definition", "e", u, false, []bson.D{parent}, false, "e"},
		{"definition slot", "s", u, false, []bson.D{child, parent}, false, "e"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			var row bson.M
			var id string
			var err error
			if tc.checkout {
				row, id, err = CheckoutParent(t.Context(), db.DB, tc.viewer, tc.id)
			} else {
				row, id, err = definitionParent(t.Context(), db.DB, tc.viewer, tc.id, false)
			}
			if (err != nil) != tc.fail || id != tc.want || len(db.Commands) != len(tc.steps) || id != "" && row["ownerUserId"] != "u" {
				t.Fatal(id, row, err, len(db.Commands))
			}
		})
	}
}

func TestCheckoutDateRange(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	event := bson.M{"upcomingSlots": bson.A{bson.M{}, bson.M{"startAtIso": "2026-01-01"}, bson.M{"startAtIso": "2026-01-02"}, bson.M{"startAtIso": "2026-01-03", "endAtIso": "2026-01-04"}, bson.M{"startAtIso": "2026-01-05"}}}
	for _, tc := range []struct {
		view, start, end string
		past, basket     bool
		want             int
	}{
		{"", "", "", false, false, 3}, {"day", "2026-01-03T00:00:00Z", "2026-01-03", false, false, 2},
		{"day", "2026-01-03", "2026-01-04", false, false, 1}, {"day", "2026-01-01", "2026-01-01", true, false, 1},
		{"basket", "2026-01-03", "2026-01-04", false, true, 3},
	} {
		rows := checkoutOccurrences(event, dto.CheckoutSlotsQuery{View: tc.view, RangeStart: tc.start, RangeEnd: tc.end}, tc.past, tc.basket, now)
		if len(rows) != tc.want {
			t.Fatal(tc, rows)
		}
	}
	days := checkoutDays([]dto.CheckoutSlot{{}, {StartAtISO: "2026-01-01", AvailableSlots: 1, Amount: 3, BookedByViewer: true}, {StartAtISO: "2026-01-01", AvailableSlots: 1, Amount: 5}, {StartAtISO: "2026-01-01", Amount: 1}, {StartAtISO: "2026-01-01", AvailableSlots: 1, Amount: 2}})
	if len(days) != 1 || days[0].LowestAmount != 2 || !days[0].BookedByViewer {
		t.Fatal(days)
	}
	if slots := basketSlots(nil, nil, nil, ""); len(slots) != 0 {
		t.Fatal(slots)
	}
}

func TestCheckoutSlotPages(t *testing.T) {
	ctx := t.Context()
	q := dto.CheckoutSlotsQuery{Cursor: "bad", Limit: new(1)}
	reservations := dto.CheckoutReservations{Slots: map[string]int{"a": 1}, Optional: map[string]int{"opt": 2}}
	opt := bson.M{"optional": true, "id": "opt", "capacityMax": 5, "pricing": bson.M{"enabled": true, "basePrice": 4.5, "currency": "eur"}}
	definitions := bson.A{nil, bson.M{}, opt, bson.M{"id": "off", "optional": true, "pricing": bson.M{"enabled": false}}, bson.M{"optional": true, "pricing": bson.M{}}, bson.M{"id": "free", "optional": true}}
	slot := func(id, date string) bson.M {
		return bson.M{"id": id, "startAtIso": date, "capacityTotal": 6, "acceptedMembers": 2, "pendingMembers": 1}
	}
	parent := bson.M{"sourceId": "e", "title": "parent", "subEventsEnabled": true, "subEventDefinitions": definitions, "slotTemplates": bson.A{nil, bson.M{"subEventDefinitions": bson.A{opt}}}, "upcomingSlots": bson.A{slot("b", "2099-01-02"), slot("a", "2099-01-01"), slot("x", "2000-01-01"), slot("y", "2000-01-02")}}
	booked := eventRows(bson.M{"ownerId": "a"})
	db := testdb.Offline(t, booked, booked, booked, booked, testdb.Failure())
	first, err := CheckoutSlots(ctx, db.DB, parent, "e", "u", q, nil, reservations)
	if err != nil || first.Total != 2 || listParam(first.NextCursor) != "1" || !first.Slots[0].BookedByViewer || first.Slots[0].AvailableSlots != 2 || len(first.OptionalSubEvents) != 4 {
		t.Fatal(first, err)
	}
	if item := first.OptionalSubEvents[0]; item.Amount != 4.5 || item.Currency != "EUR" || item.AvailableCount != 3 || len(item.PricingSummaryRows) != 1 {
		t.Fatal(item)
	}
	q.Cursor = *first.NextCursor
	if last, err := CheckoutSlots(ctx, db.DB, parent, "e", "u", q, nil, reservations); err != nil || last.Slots[0].ID != "b" || last.NextCursor != nil {
		t.Fatal(last, err)
	}
	if past, err := CheckoutSlots(ctx, db.DB, parent, "e", "u", dto.CheckoutSlotsQuery{Order: "past"}, nil, reservations); err != nil || past.Slots[0].ID != "y" {
		t.Fatal(past, err)
	}
	basket := &dto.CheckoutBasket{Items: []dto.CheckoutBasketItem{{Kind: "asset"}, {Kind: "event"}, {Kind: "event", SlotSourceID: "a"}, {Kind: "event", SlotSourceID: "b", SelectedDateKey: "2099-01-02", ResultState: "succeeded", Quantity: 2}, {Kind: "event", SlotSourceID: "removed"}}}
	b, err := CheckoutSlots(ctx, db.DB, parent, "e", "u", dto.CheckoutSlotsQuery{View: "basket"}, basket, reservations)
	if err != nil || b.Total != 3 || b.Slots[0].ID != "removed" || b.Slots[1].ID != "a" || b.Slots[2].AvailableSlots != 2 || !b.Slots[2].BookedByViewer {
		t.Fatal(b, err)
	}
	if _, err = CheckoutSlots(ctx, db.DB, parent, "e", "u", q, nil, reservations); err == nil {
		t.Fatal("bookings")
	}
	for _, invalid := range []bson.M{{"pricing": "bad"}, {"subEventsEnabled": true, "subEventDefinitions": bson.A{bson.M{"optional": true, "pricing": "bad"}}}} {
		if _, err = CheckoutSlots(ctx, nil, invalid, "e", "u", q, nil, reservations); err == nil {
			t.Fatal("pricing")
		}
	}
	if empty, err := CheckoutSlots(ctx, nil, nil, "e", "u", q, nil, reservations); err != nil || empty.Total != 0 || empty.Currency != "USD" {
		t.Fatal(empty, err)
	}
	if got, err := bookedSlots(ctx, nil, "u", []bson.M{{}}); err != nil || got != nil {
		t.Fatal(got, err)
	}
}
