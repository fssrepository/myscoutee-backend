package service

import (
	"testing"
	"time"

	shared "github.com/fssrepository/myscoutee-backend/go/common/dto"
	"github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestEventQuoteUsesConfiguredPriceAndNormalizedDistinctPromos(t *testing.T) {
	cfg := &shared.PricingConfig{Enabled: new(true), BasePrice: new(30.0), Currency: new("EUR"), Audience: &shared.PricingAudienceSettings{
		Enabled: new(true), PromoCodes: []shared.PricingPromoCode{
			{ID: new("  fixed "), Code: new(" early "), Action: &shared.PricingAction{Kind: new("decrease_amount"), Value: new(5.0)}},
			{Code: new("EARLY"), Action: &shared.PricingAction{Kind: new("set_exact_price"), Value: new(1.0)}},
			{Code: new(" half "), Action: &shared.PricingAction{Kind: new("decrease_percent"), Value: new(50.0)}},
			{Code: new(" ")},
		},
	}}
	promos := configuredPromos(cfg)
	if len(promos) != 2 || *promos["EARLY"].ID != "fixed" || *promos["HALF"].Code != "HALF" {
		t.Fatal(promos)
	}
	parent := bson.M{"sourceId": "event", "title": "Concert"}
	slot := bson.M{"id": "day", "slotTemplateId": "matinee", "startAtIso": "2026-09-20T13:00:00Z"}
	forged := dto.CheckoutBasketItem{SourceID: "other", Amount: 1, Currency: "JPY", Quantity: 100, Label: "Wrong", SubEventID: "unexpected"}
	selected := []shared.PricingPromoCode{promos["EARLY"], promos["HALF"]}
	quote := mainQuote(parent, slot, forged, "pay", cfg, false, selected, time.Time{}).item
	if quote.Amount != 12.5 || quote.Currency != "EUR" || quote.Quantity != 1 || quote.SourceID != "event" || quote.Label != "Concert" || quote.SlotSourceID != "day" || quote.SubEventID != "" || quote.SelectedDateKey != "2026-09-20" {
		t.Fatalf("quote %+v", quote)
	}
	if rows := quote.PricingSummaryRows; len(rows) != 3 || rows[1].Key != "promo:fixed" || rows[2].Key != "promo:HALF" {
		t.Fatal(rows)
	}
	cfg.BasePrice = new(1.0)
	if mainQuote(parent, slot, forged, "pay", cfg, false, selected, time.Time{}).item.Amount != 0 {
		t.Fatal("discount made a negative price")
	}
	cfg.Audience.Enabled = new(false)
	if len(configuredPromos(cfg)) != 0 {
		t.Fatal("disabled audience")
	}
	cfg.Audience.Enabled = new(true)
	cfg.Enabled = new(false)
	if len(configuredPromos(cfg)) != 0 || mainQuote(parent, slot, forged, "pay", cfg, false, nil, time.Time{}).item.Amount != 0 {
		t.Fatal("disabled pricing")
	}
}

func TestOptionalItemMustMatchOneSelectedSlot(t *testing.T) {
	parent := bson.M{"sourceId": "ev", "slotTemplates": bson.A{
		bson.M{"id": "day", "subEventDefinitions": bson.A{bson.M{"id": "meal", "optional": false}}},
		bson.M{"id": "evening", "subEventDefinitions": bson.A{bson.M{"id": "meal", "name": "Dinner", "optional": true, "pricing": bson.M{"basePrice": 8.0, "currency": "EUR"}}}},
	}}
	var quotes []checkoutQuote
	for _, slot := range []string{"day", "evening"} {
		quotes = append(quotes, mainQuote(parent, bson.M{"id": "s-" + slot, "slotTemplateId": slot}, dto.CheckoutBasketItem{}, "pay", nil, false, nil, time.Time{}))
	}
	for _, tc := range []struct {
		id, slot string
		want     int
	}{
		{"meal", "", 422}, {"meal", "s-day", 422}, {"meal", "unknown", 422}, {"", "s-evening", 422}, {"meal", "s-evening", 200},
	} {
		got, code := optionalQuote(parent, quotes, dto.CheckoutBasketItem{SubEventID: tc.id, SlotSourceID: tc.slot, Amount: 1}, "pay", time.Time{})
		if code != tc.want || code == 200 && (got.Amount != 8 || got.Label != "Dinner" || got.SlotSourceID != tc.slot || got.Currency != "EUR") {
			t.Errorf("%+v => %d %+v", tc, code, got)
		}
	}
}
