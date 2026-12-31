package service

import (
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestCheckoutParentAndSlotSelection(t *testing.T) {
	ctx := t.Context()
	child := bson.M{"parentEventId": "p"}
	parent := bson.M{"sourceId": "p", "pricing": bson.M{}, "ownerUserId": "o", "creatorUserId": "o", "title": "Parent"}
	db := testdb.Offline(t, payRows(child), payRows(parent, bson.M{"status": "DR", "ownerUserId": "other"}), payRows(bson.M{}, child))
	got, status := checkoutParent(ctx, db.DB, "s")
	if status != 200 || got["title"] != "Parent" || db.Commands[1].Lookup("filter", "sourceId").StringValue() != "p" {
		t.Fatal(status, got)
	}
	slot, status := checkoutSlot(ctx, db.DB, got, "s")
	if status != 200 || slot["title"] != "Parent" || slot["id"] != "s" {
		t.Fatal(status, slot)
	}
	if _, status := checkoutParent(ctx, testdb.Offline(t, payRows(child), payRows(child)).DB, "s"); status != 404 {
		t.Fatal(status)
	}
	if got, status := checkoutParent(ctx, testdb.Offline(t, payRows(bson.M{"generated": true})).DB, "s"); status != 200 || got["generated"] != true {
		t.Fatal(status, got)
	}
	for _, tc := range []struct {
		reply bson.D
		want  int
	}{{payRows(child), 422}, {payRows(), 422}, {testdb.Failure(), 503}} {
		if slot, status := checkoutSlot(ctx, testdb.Offline(t, tc.reply).DB, bson.M{"sourceId": "other"}, "s"); status != tc.want || slot != nil {
			t.Fatal(status, slot)
		}
	}
}

func TestCheckoutPaymentDeadline(t *testing.T) {
	start := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	req := &dto.CheckoutRequest{SourceID: "ev"}
	for _, tc := range []struct {
		row    bson.M
		hours  int
		status int
	}{
		{bson.M{"workspaceGroupId": "other"}, 0, 404},
		{bson.M{"pricing": bson.M{}}, 4, 200},
		{bson.M{"pricing": bson.M{"enabled": false}}, 0, 200},
		{bson.M{"pricing": bson.M{}, "paymentDeadlineEnabled": false}, 0, 200},
		{bson.M{"pricing": bson.M{}, "paymentDeadlineHours": 2}, 2, 200},
	} {
		tc.row["startAtIso"] = start.Format(time.RFC3339)
		got, status := checkoutDeadline(t.Context(), testdb.Offline(t, payRows(tc.row)).DB, nil, req)
		if status != tc.status || status == 200 && !got.Equal(start.Add(-time.Duration(tc.hours)*time.Hour)) {
			t.Error(tc, got, status)
		}
	}
	if _, status := checkoutDeadline(t.Context(), testdb.Offline(t, payRows(bson.M{})).DB, nil, req); status != 422 {
		t.Fatal(status)
	}
	req.BasketItems = []*dto.CheckoutBasketItem{nil, {SlotSourceID: "a"}, {SlotSourceID: "b"}}
	if _, status := checkoutDeadline(t.Context(), testdb.Offline(t, payRows(bson.M{}), testdb.Failure()).DB, nil, req); status != 503 {
		t.Fatal(status)
	}
	slots := bson.A{bson.M{"id": "a", "startAtIso": start.Add(time.Hour).Format(time.RFC3339)}, bson.M{"id": "b", "startAtIso": start.Format(time.RFC3339)}}
	got, status := checkoutDeadline(t.Context(), testdb.Offline(t, payRows(bson.M{"upcomingSlots": slots})).DB, nil, req)
	if status != 200 || !got.Equal(start) {
		t.Fatal(status, got)
	}
}

func pricedEvent() bson.M {
	promo := bson.M{"code": "EARLY", "action": bson.M{"kind": "decrease_amount", "value": 2.0}}
	return bson.M{"sourceId": "ev", "pricing": bson.M{"basePrice": 10.0, "currency": "EUR", "audience": bson.M{"enabled": true, "promoCodes": bson.A{promo}}},
		"upcomingSlots":       bson.A{bson.M{"id": "a"}, bson.M{"id": "b"}},
		"subEventDefinitions": bson.A{nil, bson.M{"id": "free", "optional": true}, bson.M{"id": "bad", "optional": true, "pricing": 1}, bson.M{"id": "usd", "optional": true, "pricing": bson.M{"currency": "USD", "basePrice": 1.0}}},
		"slotTemplates":       bson.A{bson.M{}},
	}
}
func vipInvitation() bson.D {
	return payRows(bson.M{"status": "pending", "requestKind": "invite", "eventVipOfferedPricing": bson.M{"basePrice": 10.0, "currency": "EUR", "audience": bson.M{"enabled": true, "vipPrice": 4.0}}})
}
func TestValidateCheckoutPromoAndInvitation(t *testing.T) {
	event := payRows(pricedEvent())
	for _, tc := range []struct {
		source string
		reply  bson.D
		want   int
		valid  bool
	}{
		{"", nil, 400, false}, {"ev", payRows(), 404, false}, {"ev", payRows(bson.M{"workspaceGroupId": "other"}), 404, false},
		{"ev", payRows(bson.M{"pricing": 1}), 503, false}, {"ev", payRows(bson.M{}), 200, false}, {"ev", payRows(bson.M{"pricing": bson.M{}}), 200, false},
		{"ev", payRows(bson.M{"pricing": bson.M{"audience": bson.M{}}}), 200, false}, {"ev", event, 200, true},
	} {
		got, status := ValidatePromo(t.Context(), testdb.Offline(t, tc.reply).DB, nil, tc.source, " early ")
		if status != tc.want || status == 200 && (got.Valid != tc.valid || got.Code != "EARLY" || got.Valid && (got.PromoCode == nil || got.Effect == nil) || !got.Valid && pricingText(got.MessageKey) != InvalidPromoKey) {
			t.Error(tc, status, got)
		}
	}
	for _, tc := range []struct {
		steps []bson.D
		want  int
		vip   bool
	}{
		{[]bson.D{payRows()}, 200, false}, {[]bson.D{testdb.Failure()}, 503, false}, {[]bson.D{event, testdb.Failure()}, 503, false}, {[]bson.D{event, vipInvitation()}, 200, true},
	} {
		got, status := InvitationPricing(t.Context(), testdb.Offline(t, tc.steps...).DB, "ev", "u")
		if status != tc.want || (got != nil) != tc.vip {
			t.Error(status, got)
		}
	}
}

func TestRepriceCheckoutRebuildsOrder(t *testing.T) {
	user := bson.M{"userId": "u"}
	event := payRows(pricedEvent())
	req := dto.CheckoutRequest{SourceID: "ev", AppliedPromoCodes: []string{"early", " EARLY "}, BasketItems: []*dto.CheckoutBasketItem{
		nil, {Kind: "event", SlotSourceID: "a", Amount: 999}, {Kind: "resource"}, {ID: "r", Kind: "resource", Amount: 50}, {Kind: "event", SlotSourceID: "b"}, {Kind: "sub_event", SubEventID: "free", SlotSourceID: "b"},
	}}
	got, status := RepriceCheckout(t.Context(), testdb.Offline(t, event, payRows()).DB, user, req)
	if status != 200 || got.TotalAmount != 16 || len(got.LineItems) != 4 || got.LineItems[1].ID != "r" || got.LineItems[1].Amount != 0 || got.SlotSourceID != "a" || len(got.AppliedPromoCodes) != 1 {
		t.Fatal(status, got)
	}
	req = dto.CheckoutRequest{SourceID: "a", OptionalSubEventIDs: []string{"free"}}
	got, status = RepriceCheckout(t.Context(), testdb.Offline(t, payRows(bson.M{"parentEventId": "ev"}), event, vipInvitation()).DB, user, req)
	if status != 200 || got.SourceID != "ev" || got.SlotSourceID != "a" || got.TotalAmount != 4 || len(got.BasketItems) != 2 {
		t.Fatal(status, got)
	}
	req = dto.CheckoutRequest{SourceID: "ev", BasketItems: []*dto.CheckoutBasketItem{{Kind: "sub_event", SubEventID: "free", SlotSourceID: "b"}}}
	got, status = RepriceCheckout(t.Context(), testdb.Offline(t, event, payRows()).DB, user, req)
	if status != 200 || got.SlotSourceID != "b" || got.BasketItems[0].Kind != "event" || got.TotalAmount != 10 {
		t.Fatal(status, got)
	}
}

func TestRepriceCheckoutValidation(t *testing.T) {
	user := bson.M{"userId": "u"}
	event, none, fail := payRows(pricedEvent()), payRows(), testdb.Failure()
	if _, status := RepriceCheckout(t.Context(), nil, nil, dto.CheckoutRequest{SourceID: "ev"}); status != 400 {
		t.Fatal(status)
	}
	for _, tc := range []struct {
		name  string
		req   dto.CheckoutRequest
		steps []bson.D
		want  int
	}{
		{"missing source", dto.CheckoutRequest{}, nil, 400},
		{"unavailable", dto.CheckoutRequest{SourceID: "ev"}, []bson.D{fail}, 503},
		{"workspace", dto.CheckoutRequest{SourceID: "ev"}, []bson.D{payRows(bson.M{"workspaceGroupId": "other"})}, 404},
		{"cancelled", dto.CheckoutRequest{SourceID: "ev"}, []bson.D{payRows(bson.M{"cancelledAtIso": "x"})}, 409},
		{"bad pricing", dto.CheckoutRequest{SourceID: "ev"}, []bson.D{payRows(bson.M{"pricing": 1})}, 503},
		{"vip", dto.CheckoutRequest{SourceID: "ev"}, []bson.D{event, fail}, 503},
		{"resource only", dto.CheckoutRequest{SourceID: "ev", BasketItems: []*dto.CheckoutBasketItem{nil, {Kind: "resource"}}}, []bson.D{none}, 200},
		{"event", dto.CheckoutRequest{SourceID: "ev", BasketItems: []*dto.CheckoutBasketItem{{Kind: "event"}}}, []bson.D{none}, 404},
		{"sub event", dto.CheckoutRequest{SourceID: "ev", BasketItems: []*dto.CheckoutBasketItem{{Kind: "sub_event"}}}, []bson.D{none}, 404},
		{"promo", dto.CheckoutRequest{SourceID: "ev", AppliedPromoCodes: []string{"invalid"}}, []bson.D{event, none}, 422},
		{"slot", dto.CheckoutRequest{SourceID: "ev", SlotSourceID: "unknown"}, []bson.D{event, none, none}, 422},
		{"unknown optional", dto.CheckoutRequest{SourceID: "ev", OptionalSubEventIDs: []string{"unknown"}}, []bson.D{event, none}, 422},
		{"bad optional", dto.CheckoutRequest{SourceID: "ev", BasketItems: []*dto.CheckoutBasketItem{{Kind: "sub_event", SubEventID: "bad"}}}, []bson.D{event, none}, 503},
		{"mixed", dto.CheckoutRequest{SourceID: "ev", OptionalSubEventIDs: []string{"usd"}}, []bson.D{event, none}, 422},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, status := RepriceCheckout(t.Context(), testdb.Offline(t, tc.steps...).DB, user, tc.req)
			if status != tc.want || (got != nil) != (status == 200) {
				t.Fatal(status, got)
			}
		})
	}
}
