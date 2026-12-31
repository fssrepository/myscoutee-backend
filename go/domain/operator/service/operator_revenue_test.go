package service

import (
	"math"
	"testing"
	"testing/synctest"
	"time"

	payments "github.com/fssrepository/myscoutee-backend/go/domain/payments/service/revenue"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	p "github.com/fssrepository/myscoutee-registry/registry/protocol"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestRevenueRounding(t *testing.T) {
	for _, tc := range []struct {
		amount       float64
		digits, want int64
	}{
		{0, 2, 0}, {1, 2, 100}, {1.005, 2, 100}, {1.015, 2, 102}, {1.0051, 2, 101}, {1.006, 2, 101}, {1.004, 2, 100}, {2.5, 0, 2}, {3.5, 0, 4}, {.0123, 4, 123},
	} {
		if v, ok := revenueMinor(tc.amount, tc.digits); !ok || v != tc.want {
			t.Fatal(tc, v, ok)
		}
	}
	for _, v := range []float64{-1, math.Inf(1), math.NaN(), float64(p.MaximumRevenueMinor)} {
		if _, ok := revenueMinor(v, 4); ok {
			t.Fatal(v)
		}
	}
	for _, r := range []payments.Payment{
		{Currency: "?"}, {Currency: "EUR", Amount: -1}, {Currency: "EUR"}, {Currency: "EUR", Amount: 1, Status: "approved", Refund: 1},
		{Currency: "EUR", Amount: 1, Refund: -1}, {Currency: "EUR", Amount: 1}, {Currency: "EUR", Amount: 1, Refund: 2}, {Currency: "EUR", Amount: 1, Refund: 1, RefundCurrency: "USD"},
	} {
		if _, _, _, ok := paymentAmounts(r); ok {
			t.Fatal(r)
		}
	}
	if c, a, r, ok := paymentAmounts(payments.Payment{Currency: " eur ", Amount: 3, Refund: 2, RefundCurrency: "EUR"}); !ok || c != "EUR" || a != 300 || r != 200 {
		t.Fatal(c, a, r, ok)
	}
	for _, point := range []revenuePoint{{captured: p.MaximumRevenueMinor}, {refunded: p.MaximumRevenueMinor}, {count: p.MaximumRevenuePaymentCount}} {
		if point.addPayment(1, 1, "u") {
			t.Fatal(point)
		}
	}
}
func TestDailyPaymentHistory(t *testing.T) {
	const at = "2025-01-03T01:00:00+02:00"
	db := testdb.Offline(t, opRows(bson.M{}, paymentRow(at, "EUR", 1), paymentRow(at, "EUR", 2), paymentRow("2025-01-03T00:00:00Z", "EUR", 3), paymentRow("2025-01-01T00:00:00Z", "?", 3)))
	got, err := dailyHistory(t.Context(), db.DB, "2025-01-03")
	if err != nil || len(got) != 2 || len(got["2025-01-01"]) != 0 || got["2025-01-02"]["EUR"].captured != 300 {
		t.Fatal(got, err)
	}
}
func TestRevenueUnitAndProjectionLimits(t *testing.T) {
	units := map[string]int64{"EUR": math.MaxInt64}
	price := bson.M{"currency": "EUR", "basePrice": int32(1)}
	for _, d := range []bson.M{nil, {"enabled": false}, {}, {"currency": "EUR"}, {"currency": "EUR", "basePrice": int64(0)}, price} {
		addUnit(units, d)
	}
	if units["EUR"] != math.MaxInt64 {
		t.Fatal(units)
	}
	summary := revenueSummary{currencies: map[string]*currencySummary{}, events: map[string]bool{}, assets: map[string]bool{}, start: "2025-01-01", end: "2025-01-31"}
	summary.addProduct(bson.M{}, false)
	summary.addProduct(bson.M{}, true)
	summary.addProduct(bson.M{"sourceId": "s"}, false)
	summary.addProduct(bson.M{"assetId": "a", "quantity": int64(1 << 60), "pricing": price}, true)
	if len(summary.currencies) != 0 {
		t.Fatal(summary.currencies)
	}
	c := summary.currency("EUR")
	for _, asset := range []bool{false, true} {
		doc := bson.M{"assetId": "a", "sourceId": "s", "pricing": price, "createdDate": "2025-02-01T00:00:00Z"}
		summary.addProduct(doc, asset)
		c.assetAmount = math.MaxInt64
		c.eventAmount = math.MaxInt64
		summary.addProduct(doc, asset)
		c.assetAmount = 0
		c.eventAmount = 0
	}
	if len(c.timeline) != 0 || c.assets != 1 || c.events != 1 {
		t.Fatal(c)
	}
}

func TestOperatorRevenue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		at := time.Now().UTC().Format(time.RFC3339)
		price := bson.M{"currency": "eur", "basePrice": 2.5, "slotPricingEnabled": true, "slotOverrides": bson.A{bson.M{"price": "bad"}, bson.M{"price": int64(3)}}}
		events := opRows(bson.M{"sourceId": "e", "createdDate": at, "capacityTotal": int32(2), "pricing": price, "subEvents": bson.A{nil, bson.M{}, bson.M{"optional": true, "pricing": price}}})
		var assets []bson.M
		for _, label := range []string{"vehicle", "property", "gear", "gear", "Misc."} {
			assets = append(assets, bson.M{"assetId": "a", "category": label, "quantity": int32(2), "updatedDate": at, "pricing": price,
				"requests": bson.A{nil, bson.M{"userId": "x"}, bson.M{"userId": "x", "status": "accepted"}, bson.M{"userId": "y", "status": "Accepted", "requestKind": "borrow"}}})
		}
		event, asset := paymentRow(at, "EUR", 5), paymentRow(at, "EUR", 3)
		event["sourceId"], event["userId"] = "e", "buyer"
		asset["sourceId"], asset["userId"] = "a", "borrower"
		rows := opRows(bson.M{}, event, event, asset, paymentRow("", "EUR", 1), paymentRow(at, "JPY", float64(p.MaximumRevenueMinor)), paymentRow(at, "JPY", 1))
		db := testdb.Offline(t, events, opRows(assets...), rows)
		data, code := Revenue(ctx, db.DB)
		if code != 200 {
			t.Fatal(code)
		}
		currencies := data["currencies"].([]bson.M)
		c := currencies[0]
		if len(currencies) != 2 || c["currencyCode"] != "EUR" || c["projectedEventMinor"] != int64(1200) || c["projectedAssetMinor"] != int64(3000) || c["eventBuyers"] != 1 || c["assetBorrowers"] != 2 || c["paymentCount"] != int64(4) || c["payingUsers"] != 2 || currencies[1]["paymentCount"] != int64(1) {
			t.Fatal(c)
		}
		cats := c["assetCategories"].([]bson.M)
		if len(cats) != 4 || cats[0]["key"] != "supplies" || cats[0]["payableAssets"] != int64(2) {
			t.Fatal(cats)
		}
		days := c["timeline"].([]bson.M)
		if len(days) != 14 || days[13]["netPaymentMinor"] != int64(1300) || days[13]["payableAssets"] != int64(5) || days[0]["paymentCount"] != int64(0) {
			t.Fatal(days)
		}
	})
}

func TestRevenueDatabaseErrors(t *testing.T) {
	none, fail := opRows(), testdb.Failure()
	for _, steps := range [][]bson.D{{fail}, {none, fail}, {none, none, fail}} {
		if out, code := Revenue(t.Context(), testdb.Offline(t, steps...).DB); out != nil || code != 503 {
			t.Fatal(out, code)
		}
	}
	s, _ := operatorDB(t, nil, opRows(bson.M{}))
	rejectOperatorDocument(&s, 0)
	if out, code := Revenue(t.Context(), s.DB); out != nil || code != 503 {
		t.Fatal(out, code)
	}
}
