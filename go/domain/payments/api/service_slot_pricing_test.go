package api

import (
	"math"
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/common/dto"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestSlotPricingCombinesOrderedRulesWithBoundsAndVIP(t *testing.T) {
	now := time.Date(2026, 9, 18, 16, 0, 0, 0, time.UTC)
	cfg := &dto.PricingConfig{
		Mode: new("hybrid"), Currency: new(" eur "), BasePrice: new(10.0),
		SlotPricingEnabled: new(true), SlotOverrides: []dto.PricingSlotOverride{{SlotID: new("pm"), Price: new(20.0)}},
		DemandRulesEnabled: new(true), DemandRules: []dto.PricingDemandRule{
			{ID: new("busy"), CapacityFilledPercent: new(int32(75)), Action: &dto.PricingAction{Kind: new("increase_percent"), Value: new(50.0)}, AppliesTo: new("selected_slots"), SlotIDs: []string{" pm "}},
			{ID: new("empty"), CapacityFilledPercent: new(int32(25)), Operator: new("lte"), Action: &dto.PricingAction{Kind: new("decrease_percent"), Value: new(10.0)}},
		},
		TimeRulesEnabled: new(true), TimeRules: []dto.PricingTimeRule{
			{ID: new("soon"), Trigger: new("hours_before_start"), OffsetValue: new(int32(2)), Action: &dto.PricingAction{Kind: new("decrease_amount"), Value: new(1.0)}},
		},
		Audience: &dto.PricingAudienceSettings{Enabled: new(true), VipPrice: new(8.0), InviteOnlyDiscountPercent: new(int32(25))},
		MinPrice: new(7.0), MaxPrice: new(28.0),
	}
	for _, tc := range []struct {
		name, template string
		filled, hours  int
		vip            bool
		want           float64
		keys           []string
	}{
		{"threshold and maximum", "pm", 3, 2, false, 28, []string{"base", "demand:busy", "time:soon", "max-price"}},
		{"outside time window", "pm", 2, 3, false, 20, []string{"base"}},
		{"different template", "am", 3, 2, false, 9, []string{"base", "time:soon"}},
		{"low occupancy", "am", 1, 3, false, 9, []string{"base", "demand:empty"}},
		{"invite replaces demand and time", "pm", 4, 1, true, 7, []string{"base", "invitation", "min-price"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			slot := SlotPricing{Template: tc.template, StartsAt: now.Add(time.Duration(tc.hours) * time.Hour).Format(time.RFC3339), Capacity: 4, Accepted: tc.filled, VIPEligible: tc.vip}
			p := CalculateSlotPricing(cfg, slot, now)
			if p.Amount != tc.want || p.Currency != "EUR" || len(p.Rows) != len(tc.keys) {
				t.Fatalf("quote %+v", p)
			}
			total := 0.0
			for i, r := range p.Rows {
				if r.Key != tc.keys[i] || r.Currency != "EUR" || r.Amount == nil || r.Multiplier != 1 {
					t.Fatalf("row %d %+v", i, r)
				}
				total += *r.Amount
			}
			if RoundMoney(total) != p.Amount {
				t.Fatalf("rows total %v, quote %v", total, p.Amount)
			}
			if tc.vip {
				preview := PreviewSlotPricing(cfg, slot, now)
				if preview.Amount != 28 || preview.Rows[0].Key != "base:pm" {
					t.Fatalf("preview leaked member pricing %+v", preview)
				}
			}
		})
	}
}

func TestPriceAdjustmentKindsAndPrecision(t *testing.T) {
	for _, tc := range []struct {
		kind        string
		value, want float64
		detail      string
	}{
		{"set_exact_price", 12.5, 12.5, "= 12.5"}, {"increase_amount", 1, 21, "+1.0"}, {"decrease_amount", 30, 0, "-30.0"},
		{"increase_percent", 25, 25, "+25.0%"}, {"decrease_percent", 120, 0, "-120.0%"}, {"increase_amount", math.NaN(), 20, "+0.0"},
		{"increase_amount", math.Inf(1), 20, "+0.0"}, {"decrease_amount", -3, 20, "-0.0"},
	} {
		amount, detail := PricingAdjustment(20, &dto.PricingAction{Kind: &tc.kind, Value: &tc.value}, false)
		if amount != tc.want || detail != tc.detail {
			t.Errorf("%s %v -> %v %q", tc.kind, tc.value, amount, detail)
		}
	}
	for mode, want := range map[string]float64{"whole": 11, "half": 10.5, "": 10.67} {
		p := QuoteServiceSlot(&dto.PricingConfig{Rounding: &mode, BasePrice: new(10.666)}, "", "", 0, time.Time{})
		if p.Amount != want || len(p.Rows) != 2 || p.Rows[1].Key != "rounding" {
			t.Errorf("%s: %+v", mode, p)
		}
	}
}

func TestSlotCalendarScopeAndReadPricing(t *testing.T) {
	rule := dto.PricingTimeRule{Trigger: new("specific_date"), SpecificDateStart: new("2026-09-10"), SpecificDateEnd: new("2026-09-20"), AppliesTo: new("selected_slots"), SlotIDs: []string{"evening"}}
	for _, tc := range []struct {
		slot, date string
		want       bool
	}{
		{"evening", "2026-09-10", true}, {"evening", "2026-09-20T23:59:59Z", true}, {"evening", "2026-09-21", false},
		{"morning", "2026-09-15", false}, {"", "2026-09-15", false}, {"evening", "", false},
	} {
		if matchesTimeRule(rule, 0, tc.slot, tc.date) != tc.want {
			t.Errorf("date rule %+v", tc)
		}
	}
	rule = dto.PricingTimeRule{OffsetValue: new(int32(2))}
	if !matchesTimeRule(rule, 48, "", "") || matchesTimeRule(rule, 49, "", "") {
		t.Fatal("day window")
	}
	if cfg, err := ReadPricing(bson.M{}); err != nil || cfg != nil {
		t.Fatal("missing pricing")
	}
	if _, err := ReadPricing(bson.M{"pricing": bson.M{"basePrice": "free"}}); err == nil {
		t.Fatal("accepted malformed price")
	}
	cfg, err := ReadPricing(bson.M{"pricing": bson.M{"enabled": false, "currency": "HUF", "basePrice": 5000.0}})
	if err != nil {
		t.Fatal(err)
	}
	if p := CalculateSlotPricing(cfg, SlotPricing{}, time.Time{}); p.Amount != 0 || p.Currency != "HUF" || len(p.Rows) != 0 {
		t.Fatal(p)
	}
}

func TestCurrencyPrecisionAndPriceLabels(t *testing.T) {
	for code, digits := range map[string]int{"XAU": -1, "JPY": 0, "HUF": 2, "KWD": 3, "CLF": 4} {
		if n, ok := CurrencyDigits(code); !ok || n != digits {
			t.Errorf("%s precision %d", code, n)
		}
	}
	if _, ok := CurrencyDigits("ZZZ"); ok {
		t.Fatal("invalid currency")
	}
	for value, label := range map[float64]string{1e7: "1.0E7", 0.0005: "5.0E-4", 0: "0.0", 1.01: "1.01"} {
		if text := PriceNumber(value); text != label {
			t.Errorf("%v label %q", value, text)
		}
	}
}
