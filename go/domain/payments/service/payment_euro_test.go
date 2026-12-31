package service

import (
	"math"
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	jobs "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/service"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func payRows(rows ...bson.M) bson.D { return testdb.Rows("payments", rows...) }
func payValue(value any) bson.D     { return bson.D{{Key: "ok", Value: 1}, {Key: "value", Value: value}} }

func TestEuroAmountRejectsInvalidInput(t *testing.T) {
	for _, amount := range []float64{math.NaN(), math.Inf(1), math.MaxFloat64} {
		if got := euroAmount(amount, "1"); got != nil {
			t.Fatal(got)
		}
	}
}

func TestPaymentSummaryCurrencies(t *testing.T) {
	none, fail := payRows(), testdb.Failure()
	user := bson.M{"workspaceGroupId": "custom"}
	for _, steps := range [][]bson.D{{fail}, {payRows(user), fail}, {none, fail}, {none, none, fail}, {none, none, payRows(bson.M{"gross": "bad"})}} {
		if _, err := PaymentSummary(t.Context(), testdb.Offline(t, steps...).DB, "u", false); err == nil {
			t.Fatal("missing summary error")
		}
	}
	totals := payRows(bson.M{"gross": 230, "refunded": 15, "outgoing": 200, "incoming": 45, "missing": 1})
	rates := payRows(bson.M{"date": "2000-01-01"}, bson.M{"default": true}, bson.M{"default": true, "rates": bson.M{"USD": "2"}})
	for _, group := range []string{"", "myscoutee-work"} {
		db := testdb.Offline(t, payRows(bson.M{"workspaceGroupId": group, "summaryCurrency": "USD"}), rates, totals)
		got, err := PaymentSummary(t.Context(), db.DB, "u", false)
		if err != nil || got["currency"] != "USD" || got["net"] != 2.15 || got["incoming"] != 0.45 || got["missingRates"] != int64(1) {
			t.Fatal(got, err)
		}
		if db.Commands[2].Lookup("pipeline", "1", "$lookup", "from").StringValue() != "exchangeRates" {
			t.Fatal(db.Commands)
		}
	}
}

func TestAffiliateSummary(t *testing.T) {
	none, fail := payRows(), testdb.Failure()
	link := payValue(bson.M{"code": "ref"})
	count := payRows(bson.M{"n": 3})
	for _, steps := range [][]bson.D{{fail}, {link, fail}, {link, count, fail}, {link, count, none, fail}} {
		if _, err := AffiliateSummary(t.Context(), testdb.Offline(t, steps...).DB, "u"); err == nil {
			t.Fatal("missing error")
		}
	}
	partner := payRows(bson.M{"purchases": 1, "eventBookings": 2, "totals": bson.M{"HUF": bson.M{"grossMinor": 500, "refundedMinor": 150, "netMinor": 350}}})
	db := testdb.Offline(t, link, count, partner, none, none, none)
	got, err := AffiliateSummary(t.Context(), db.DB, "u")
	if err != nil || got["url"] != "/entry?affiliate=ref" || got["registered"] != int64(3) {
		t.Fatal(got, err)
	}
	revenue := got["revenue"].(bson.M)
	if revenue["currencies"].(bson.M)["HUF"].(bson.M)["net"] != 3.5 || revenue["euroSummary"].(bson.M)["currency"] != "EUR" || db.Commands[5].Lookup("pipeline", "0", "$match", "affiliateOwnerUserId").StringValue() != "u" {
		t.Fatal(got)
	}
	if err := PurgePayerRecords(t.Context(), testdb.Offline(t, testdb.Written(1)).DB, "u"); err != nil {
		t.Fatal(err)
	}
}

func TestCurrencySelection(t *testing.T) {
	user := bson.M{"userId": "u", "workspaceGroupId": "custom"}
	fail, none := testdb.Failure(), payRows()
	for _, tc := range []struct {
		profile  bson.M
		steps    []bson.D
		currency string
		want     int
	}{
		{user, []bson.D{fail}, "EUR", 503}, {nil, []bson.D{fail}, "EUR", 503}, {nil, []bson.D{none}, "XXX", 400},
		{nil, []bson.D{none, fail}, "EUR", 503}, {nil, []bson.D{none, testdb.Written(1)}, "EUR", 200},
	} {
		if code := SelectCurrency(t.Context(), testdb.Offline(t, tc.steps...).DB, tc.profile, tc.currency); code != tc.want {
			t.Fatal(code)
		}
	}
	for _, profile := range []bson.M{user, nil} {
		if got := euroSnapshot(t.Context(), testdb.Offline(t, fail).DB, profile, 3, "EUR", time.Now()); got != nil {
			t.Fatal(got)
		}
	}
	today := time.Now().UTC()
	rates := payRows(bson.M{"date": today.Format(time.DateOnly), "rates": bson.M{"USD": "2", "X": "0", "BAD": 42}}, bson.M{"_id": today.Format(time.DateOnly), "rates": bson.M{"USD": "4"}})
	_, selected, err := DisplayEuroRates(t.Context(), testdb.Offline(t, rates).DB, nil)
	if err != nil || selected["USD"] != 0.5 || len(selected) != 2 {
		t.Fatal(selected, err)
	}
	if got := euroSnapshot(t.Context(), testdb.Offline(t, rates).DB, nil, 2.25, "USD", today); got["amountMinor"] != int64(113) {
		t.Fatal(got)
	}
}

func TestMissingEuroUpdates(t *testing.T) {
	none, fail := payRows(), testdb.Failure()
	u := payRows(bson.M{"userId": "u"})
	rows := payRows(bson.M{"_id": "a", "version": 3, "userId": "u", "createdDate": "2026-01-01T10:00:00Z", "status": "approved", "currency": "EUR", "amount": 3.0}, bson.M{"userId": "u", "status": "invalid"})
	for _, steps := range [][]bson.D{{fail}, {rows, u, fail}, {rows, u, none, fail}} {
		if err := fillMissingEuro(t.Context(), jobs.Outbox{DB: testdb.Offline(t, steps...).DB}, nil, true); err == nil {
			t.Fatal("missing backfill error")
		}
	}
	if err := fillMissingEuro(t.Context(), jobs.Outbox{DB: testdb.Offline(t, none).DB}, nil, true); err != nil {
		t.Fatal(err)
	}
	db := testdb.Offline(t, rows, u, none, testdb.Written(1), testdb.Written(1))
	if err := fillMissingEuro(t.Context(), jobs.Outbox{DB: db.DB}, nil, false); err != nil {
		t.Fatal(err)
	}
	if db.Commands[3].Lookup("updates", "0", "q", "version").AsInt64() != 3 || db.Commands[3].Lookup("updates", "0", "u", "$set", "euro", "amountMinor").AsInt64() != 300 || db.Commands[4].Lookup("updates", "0", "u", "$set", "euro").Type != 0 {
		t.Fatal(db.Commands)
	}
	for _, row := range []bson.M{{"status": "approved"}, {"status": "released"}, {"status": "released", "refundedAmount": 1.0}, {"status": "approved", "currency": "XYZ", "createdDate": "2026-01-01T10:00:00Z"}} {
		if got := missingEuro(row, nil); got != nil {
			t.Fatal(got)
		}
	}
	for _, rate := range []string{"bad", "1"} {
		e := bson.M{"rate": rate}
		applyEuroRefund(e, 0)
		if (rate == "1") != (e["refunded"] == "0") {
			t.Fatal(e)
		}
	}
}

func TestExchangeRateStorage(t *testing.T) {
	if eurosPerUnit("garbage") != "" {
		t.Fatal("bad rate accepted")
	}
	if err := saveObservations(t.Context(), nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	for _, group := range []*string{nil, new("g")} {
		db := testdb.Offline(t, testdb.Written(1))
		if err := saveObservations(t.Context(), db.DB, group, []bson.M{{"_id": "day"}}); err != nil {
			t.Fatal(err)
		}
		id := db.Commands[0].Lookup("updates", "0", "q", "_id").StringValue()
		if group == nil && id != "day" || group != nil && id != "g:day" {
			t.Fatal(id)
		}
	}
	day := time.Now().UTC()
	rows := []bson.M{{"date": day.AddDate(0, 0, 1).Format(time.DateOnly)}, {"_id": day.Format(time.DateOnly)}, {"default": true, "date": "day", "rates": bson.M{"USD": "2"}}}
	if _, date, _ := paymentRate(rows, day, "USD"); date != "day" {
		t.Fatal(date)
	}
	if _, date, _ := paymentRate(rows, day, "EUR"); date != day.Format(time.DateOnly) {
		t.Fatal(date)
	}
}
