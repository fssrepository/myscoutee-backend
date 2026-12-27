package service

import (
	"slices"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestQuotesUseTheLatestEligibleRateAndKeepTheOriginalRefundBasis(t *testing.T) {
	day := time.Date(2026, 9, 20, 12, 0, 0, 0, time.UTC)
	rows := []bson.M{
		{"_id": "default-v1", "default": true, "source": "seed", "rates": bson.M{"HUF": "410", "USD": "1.20", "EUR": "1"}},
		{"_id": "2026-09-21", "source": "future", "rates": bson.M{"HUF": "999"}},
		{"_id": "2026-09-18", "source": "daily", "rates": bson.M{"HUF": "400"}},
		{"_id": "2026-09-12", "source": "old", "rates": bson.M{"USD": "2"}},
	}
	if codes, quotes := displayQuotes(rows, day); !slices.Equal(codes, []string{"EUR", "HUF", "USD"}) || quotes["HUF"] != "400" || quotes["USD"] != "1.20" || quotes["EUR"] != "1" {
		t.Fatal(codes, quotes)
	}
	if r, date, source := paymentRate(rows, day, "HUF"); r != "0.0025000000000000" || date != "2026-09-18" || source != "daily" {
		t.Fatal(r, date, source)
	}
	if _, date, source := paymentRate(rows, day.AddDate(0, 0, 15), "HUF"); date != "default-v1" || source != "seed" {
		t.Fatal(date, source)
	}
	if quoteSnapshot(rows[1:], 1, "USD", day) != nil {
		t.Fatal("used stale rate")
	}
	if r, date, source := paymentRate(nil, day, "EUR"); r != "1" || date != "2026-09-20" || source != "EUR" {
		t.Fatal(r, date, source)
	}
	euro := quoteSnapshot(rows, 5001, "HUF", day)
	if euro["amountMinor"] != int64(1250) || euro["amount"] != "12.50250000000000000" {
		t.Fatal(euro)
	}
	rows[2]["rates"] = bson.M{"HUF": "100"}
	applyEuroRefund(euro, 5001)
	if euro["refundedMinor"] != euro["amountMinor"] || euro["refunded"] != euro["amount"] {
		t.Fatal(euro)
	}
	applyEuroRefund(euro, 0)
	if euro["refunded"] != "0" || euro["refundedMinor"] != int64(0) {
		t.Fatal(euro)
	}
}

func TestMissingEuroUsesCaptureDayAndCapsRefund(t *testing.T) {
	row := bson.M{"status": "partially_refunded", "amount": 12.5, "currency": "eur", "createdDate": "2026-01-01T10:00:00Z", "capturedAtIso": "2026-01-03T11:00:00Z", "refundedAtIso": "2026-01-04T10:00:00Z", "refundedAmount": 15.0}
	if euro := missingEuro(row, nil); euro["refundedMinor"] != int64(1250) || euro["rateDate"] != "2026-01-03" {
		t.Fatal(euro)
	}
	for _, status := range []string{"failed", "expired", "authorization_pending", "released"} {
		row["status"] = status
		delete(row, "refundedAmount")
		if result := missingEuro(row, nil); result != nil {
			t.Fatal(status, result)
		}
	}
}

func TestExchangeFeedRequiresValidObservations(t *testing.T) {
	now := time.Date(2026, 9, 20, 0, 0, 0, 0, time.UTC)
	const valid = `<Cube time="2026-09-18"><Cube currency="HUF" rate="4.0000e2"/></Cube>`
	rows, err := parseExchangeRates([]byte("<Envelope>"+valid+"</Envelope>"), "rates.example", now)
	if err != nil || len(rows) != 1 || rows[0]["source"] != "rates.example" || rows[0]["rates"].(bson.M)["HUF"] != "400.00" {
		t.Fatal(rows, err)
	}
	for _, body := range []string{"", "<Cube/>", "<!DOCTYPE Cube>" + valid, valid + valid, "junk" + valid,
		`<Cube time="2026-09-21"><Cube currency="HUF" rate="400"/></Cube>`,
		`<Cube time="2026-09-18"><Cube currency="EUR" rate="0"/></Cube>`,
		`<Cube time="2026-09-18"><Cube currency="USD" rate="1"/><Cube currency="USD" rate="2"/></Cube>`,
		`<Cube time="2026-09-18"><Cube currency="usd" rate="2"/></Cube>`,
	} {
		if _, err := parseExchangeRates([]byte(body), "rates.example", now); err == nil {
			t.Errorf("accepted %q", body)
		}
	}
	for raw, want := range map[string]string{"000.00100": "0.00100", "2E3": "2000", "+42": "42", "0": "", "-1": "", "invalid": "", "1e-17": "", "1e4000000000": "", "1234567890123456789012345": ""} {
		if got := plainRate(raw); got != want {
			t.Errorf("%s produced %q", raw, got)
		}
	}
}

func TestExchangeRateSourceSeparatesDemoAndOperator(t *testing.T) {
	const sim = "http://payment-simulator:18082"
	t.Setenv("PAYMENT_SIMULATOR_BASE_URL", sim)
	t.Setenv("PAYMENT_EXCHANGE_RATE_DEVELOPMENT_HOSTS", "")
	if !ValidExchangeSource("https://rates.example/day", false) || ValidExchangeSource(sim, false) || !ValidExchangeSource(sim+"/rates", true) || ValidExchangeSource("http://payment-simulator:9999", true) {
		t.Fatal("source mixed environments")
	}
	t.Setenv("PAYMENT_EXCHANGE_RATE_DEVELOPMENT_HOSTS", " payment-simulator, ")
	if !ValidExchangeSource(sim, false) || ValidExchangeSource("https://rates.example", false) || ValidExchangeSource("http://secret@payment-simulator", false) {
		t.Fatal("development source restriction")
	}
}
