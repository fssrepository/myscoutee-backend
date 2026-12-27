package service

import (
	"math"
	"reflect"
	"strings"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestCashReceiptRejectsInvalidInputBeforeStorage(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*CashReceiptRequest)
	}{
		{"invalid request ID", func(r *CashReceiptRequest) { r.RequestID = "short" }},
		{"missing payer", func(r *CashReceiptRequest) { r.PayerUserID = "  " }},
		{"self payment", func(r *CashReceiptRequest) { r.PayerUserID = " recipient " }},
		{"unknown currency", func(r *CashReceiptRequest) { r.Currency = "invalid" }},
		{"zero", func(r *CashReceiptRequest) { r.Amount = 0 }},
		{"negative", func(r *CashReceiptRequest) { r.Amount = -10 }},
		{"nonfinite", func(r *CashReceiptRequest) { r.Amount = math.NaN() }},
		{"over limit", func(r *CashReceiptRequest) { r.Amount = 1e9 + 1 }},
		{"fractional cent", func(r *CashReceiptRequest) { r.Amount = 2.005 }},
		{"oversized note", func(r *CashReceiptRequest) { r.Note = strings.Repeat("a", 1001) }},
		{"unsupported method", func(r *CashReceiptRequest) { r.Method = new("card") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := CashReceiptRequest{RequestID: "01ab3401-fdc3-4110-ba48-92c7bb023498", Amount: 10, Currency: "EUR", PayerUserID: "payer"}
			tc.edit(&req)
			if result, code := RecordCashReceipt(t.Context(), nil, nil, "recipient", req); code != 400 || result != nil {
				t.Fatalf("%d %+v", code, result)
			}
		})
	}
}

func TestHistoryDistinguishesIncomeExpensesAndRefunds(t *testing.T) {
	for _, tc := range []struct{ dir, payer, recipient string }{{"expenses", "$ne", "$eq"}, {"income", "$eq", "$ne"}} {
		want := bson.M{"$or": bson.A{
			bson.M{"userId": "me", "recipientUserId": "other", "auditKind": bson.M{tc.payer: "refund"}},
			bson.M{"userId": "other", "recipientUserId": "me", "auditKind": bson.M{tc.recipient: "refund"}},
		}}
		if got := historyFilter("me", tc.dir, "other"); !reflect.DeepEqual(got, want) {
			t.Errorf("%s %+v", tc.dir, got)
		}
	}
	if got := historyFilter("me", "all", "me"); !reflect.DeepEqual(got, bson.M{"userId": "me", "recipientUserId": "me"}) {
		t.Fatal(got)
	}
	if _, code := PaymentHistory(t.Context(), nil, "me", "", "unknown", "", 0, 10); code != 400 {
		t.Fatal(code)
	}
}

func TestRefundLedgerKeepsPartiesAndSeparatePartialTotals(t *testing.T) {
	payment := bson.M{"_id": "p", "userId": "u", "receiptPayerName": "Payer", "recipientUserId": "r", "receiptRecipientName": "Seller", "amount": 42.0, "providerPaymentMethodRef": "private", "gatewayActionKey": "private"}
	if id := refundHistoryID(payment, 10); id != "refund:p" {
		t.Fatal(id)
	}
	setRefundAmount(payment, 10, "EUR", "date")
	if payment["refundStatus"] != "partial" || refundHistoryID(payment, 12.34) != "refund:p:1234" {
		t.Fatal(payment)
	}
	refund := bson.M{"contextEventId": "stale"}
	refundHistoryFields(refund, payment)
	if refund["auditKind"] != "refund" || refund["supersedesPaymentId"] != "p" || refund["contextEventId"] != nil || refund["providerPaymentMethodRef"] != nil || refund["gatewayActionKey"] != nil {
		t.Fatal(refund)
	}
	if id, name := historyParty(refund, "u"); id != "r" || name != "Seller" {
		t.Fatal(id, name)
	}
	if id, name := historyParty(refund, "r"); id != "u" || name != "Payer" {
		t.Fatal(id, name)
	}
	setRefundAmount(payment, 42, "EUR", "date")
	if payment["refundStatus"] != "full" || payment["refundedAmount"] != 42.0 {
		t.Fatal(payment)
	}
	for status, want := range map[string]bool{"failed": false, "released": false, "refunded": false, "approved": true, "authorized": true, "captured": true, "partially_refunded": true} {
		if refundable(bson.M{"status": status}) != want {
			t.Error(status)
		}
	}
}

func TestProviderIdentityOnlyReturnsValidatedCatalogFields(t *testing.T) {
	row := bson.M{"_id": "  Stripe  ", "label": " Stripe ", "credential": "secret"}
	got, err := paymentProvider(row)
	if err != nil || got["id"] != "stripe" || got["label"] != "Stripe" || got["credential"] != nil || got["logoUrl"] != nil || got["palette"] != nil {
		t.Fatal(got, err)
	}
	for _, logo := range []string{"assets/card.svg", "/assets/card.svg", "https://images.example/card.svg"} {
		row["logoUrl"], row["palette"], row["logoAlt"] = logo, " Blue ", " Card "
		if got, err := paymentProvider(row); err != nil || got["logoUrl"] != logo || got["palette"] != "blue" || got["logoAlt"] != "Card" {
			t.Error(got, err)
		}
	}
	for _, bad := range []struct{ key, value string }{
		{"_id", " "}, {"label", ""}, {"palette", "invalid"}, {"logoAlt", strings.Repeat("a", 161)}, {"logoUrl", "http://images.example/card.svg"}, {"logoUrl", "assets/../file.svg"}, {"logoUrl", "https://name@images.example/card.svg"}, {"logoUrl", "assets/card.svg?key=value"},
	} {
		data := bson.M{"_id": "p", "label": "Name"}
		data[bad.key] = bad.value
		if _, err := paymentProvider(data); err == nil {
			t.Error("accepted", bad)
		}
	}
}
