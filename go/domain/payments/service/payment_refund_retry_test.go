package service

import (
	"net/http"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestRefundReceiptBinding(t *testing.T) {
	result := refundResult{Provider: "stripe", AuthorizationID: "pi", Amount: 10, Currency: "EUR"}
	if result.matches("barion", "pi", 10, "EUR") || result.matches("stripe", "other", 10, "EUR") || !result.matches("stripe", "pi", 10, "eur") {
		t.Fatal("refund identity")
	}
	interceptCards(t, func(*http.Request) string {
		return `{"id":"re_1","status":"pending","currency":"eur","amount":1600,"payment_intent":"pi_1"}`
	})
	db := testdb.Offline(t, payRows(operatorConfigurationRow(t, "stripe")), payRows(bson.M{"gatewayRefundOperationKey": "new"}))
	if code := captureRefundReceipt(t.Context(), db.DB, false, refundIntent()); code != 409 {
		t.Fatal(code)
	}
}

func TestRefundLedgerReconcilesPendingHistory(t *testing.T) {
	for _, tc := range []struct {
		key           string
		delta, target float64
	}{{"", 1, 3}, {"key", 0, 3}, {"key", 1, 4}} {
		p := bson.M{"_id": "p", "refundedAtIso": "now", "refundedAmount": 3.0, "gatewayRefundOperationKey": tc.key, "gatewayRefundAmount": tc.delta, "gatewayRefundTargetAmount": tc.target}
		prior := bson.M{"_id": "refund:p", "createdDate": "first", "status": "refunded", "amount": 1.0, "refundRequestStatus": "pending"}
		db := payHistoryDB(t, payRows(prior))
		got, status := saveRefundHistory(t.Context(), db.DB, p)
		if status != 200 || got["createdDate"] != "first" || got["amount"] != 3.0 || got["refundRequestStatus"] != "approved" {
			t.Fatal(status, got)
		}
	}
}

func TestRefundNonGatewayAndCancelledRecords(t *testing.T) {
	ctx := t.Context()
	none := payRows()
	for _, provider := range []string{"cash", "bank-transfer", "dummy"} {
		p := bson.M{"_id": "p", "provider": provider, "gatewayAuthorizationId": "ignored", "amount": 4.0, "gatewayRefundTargetAmount": 4.0, "refundedAmount": 1.0}
		db := payHistoryDB(t, payRows(p), none, payRows(p))
		got, status := approvePolicyRefund(ctx, db.DB, false, "p", "now", 4, "EUR", "", "")
		if status != 200 || got["refundedAmount"] != 4.0 || got["gatewayRefundOperationKey"] != nil {
			t.Fatal(provider, status, got)
		}
	}
	for _, key := range []string{"refundRequestedTargetAmount", "eventChangeRefundEligible"} {
		p := bson.M{"_id": "p", "amount": 4.0, "refundedAmount": 4.0, "bookingStatus": "cancelled", key: true}
		db := payHistoryDB(t, payRows(p), none)
		got, status := completeEventCancellation(ctx, db.DB, false, p, "cancelled")
		if status != 200 || got["eventChangeRefundEligible"] != false || len(db.Commands) != 3 {
			t.Fatal(status, got)
		}
	}
}

func TestRefundChangedTermsReplayAndAnonymousRule(t *testing.T) {
	p := refundPayment()
	delete(p, "auditKind")
	delete(p["cancellationPolicy"].(bson.M)["rules"].(bson.A)[0].(bson.M), "id")
	db := payHistoryDB(t, payRows(p), payRows(), testdb.Written(1), testdb.Written(1), payRows(bson.M{}))
	box := &refundOutbox{}
	if _, code := RequestRefund(t.Context(), db.DB, box, "nova", "payment-1", false); code != 200 || len(box.intents) != 1 || box.intents[0].Payload["refundRuleId"] != "" {
		t.Fatal(code, box.intents)
	}
	p["eventChangeRefundEligible"] = true
	existing := refundRequestRow("pending")
	existing["refundRuleId"] = changedTermsRule
	db = payHistoryDB(t, payRows(p), payRows(existing))
	if _, code := RequestRefund(t.Context(), db.DB, box, "nova", "payment-1", true); code != 200 || len(box.intents) != 1 {
		t.Fatal(code, box.intents)
	}
}

func TestBookingCancellationPreservesExistingRefund(t *testing.T) {
	ctx := t.Context()
	p := bson.M{"_id": "p", "provider": "cash", "status": "authorized"}
	if code := cancelBooking(ctx, payHistoryDB(t).DB, nil, p, "", nil, false); code != 200 || p["bookingStatus"] != "cancelled" {
		t.Fatal(code, p)
	}
	p = bson.M{"_id": "p", "provider": "cash", "status": "captured", "refundedAmount": 2.0}
	if code := cancelBooking(ctx, payHistoryDB(t).DB, nil, p, "", nil, false); code != 200 || p["refundedAmount"] != 2.0 {
		t.Fatal(code, p)
	}
	p = refundIntent()
	delete(p, "cancellationPolicy")
	if code := cancelBooking(ctx, testdb.Offline(t, testdb.Failure()).DB, nil, p, "", nil, false); code != 503 {
		t.Fatal(code)
	}
}

func TestRefundAuthorizationReleaseReload(t *testing.T) {
	p := refundIntent()
	p["status"] = "authorized"
	p["euro"] = bson.M{}
	for _, key := range []string{"gatewayRefundOperationKey", "gatewayRefundStatus", "gatewayRefundTargetAmount", "gatewayRefundAmount"} {
		delete(p, key)
	}
	p["checkoutSessionId"] = "s"
	interceptCards(t, func(r *http.Request) string {
		if r.Method == "GET" {
			return `{"id":"pi_1","status":"requires_capture","currency":"eur","amount":3200}`
		}
		return `{"id":"pi_1","status":"canceled","currency":"eur","amount":3200}`
	})
	db := payHistoryDB(t, payRows(p), payRows(), payRows(operatorConfigurationRow(t, "stripe")), payRows(p))
	_, code := approvePolicyRefund(t.Context(), db.DB, false, "payment-1", "now", 32, "EUR", "", "")
	if code != 404 {
		t.Fatal(code, len(db.Commands))
	}
}
