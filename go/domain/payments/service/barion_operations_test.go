package service

import (
	"net/http"
	"strings"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
)

func mockBarion() barionProcessor {
	return barionProcessor{paymentGateway{provider: "barion", endpoint: barionAPI, publicURL: "https://shop.test", merchant: "merchant", credential: "test"}}
}
func TestBarionCheckoutReplies(t *testing.T) {
	ctx := t.Context()
	g := mockBarion()
	var response string
	interceptCards(t, func(*http.Request) string { return response })
	if _, code := (barionProcessor{}).barionPost(ctx, "", nil, ""); code != 503 {
		t.Fatal(code)
	}
	if _, code := (barionProcessor{}).barionState(ctx, barionPaymentID); code != 400 {
		t.Fatal(code)
	}
	if _, code := g.barionPost(ctx, "", map[string]any{"bad": func() {}}, ""); code != 400 {
		t.Fatal(code)
	}
	req := &dto.CheckoutRequest{TotalAmount: 1, Currency: "EUR", LineItems: []dto.CheckoutLineItem{{Amount: 1, Label: "Book", Detail: "One book"}}}
	if _, code := g.prepare(ctx, req, "", "", ""); code != 400 {
		t.Fatal(code)
	}
	if _, code := (barionProcessor{}).prepare(ctx, req, "s", "", ""); code != 400 {
		t.Fatal(code)
	}
	noMerchant := g
	noMerchant.merchant = ""
	if _, code := noMerchant.prepare(ctx, req, "s", "", ""); code != 400 {
		t.Fatal(code)
	}
	const prefix = `{"PaymentId":"` + barionPaymentID + `",`
	for _, tc := range []struct{ body, ref, want string }{
		{`{"Errors":[{}]}`, "", ""}, {"{}", "", ""}, {barionChallengeResult, "", ""},
		{prefix + `"PaymentRequestId":"other"}`, "", ""}, {prefix + `"RecurrenceResult":"ThreeDSAuthenticationRequired"}`, "ref", ""},
		{prefix + `"RecurrenceResult":"Failed"}`, "", ""}, {prefix + `"RecurrenceResult":"NotFound"}`, "", ""},
		{prefix + `"Status":"Prepared"}`, "", ""}, {prefix + `"PaymentRequestId":"myscoutee:s","Status":"Succeeded"}`, "", "captured"},
		{prefix + `"Status":"Authorized"}`, "", "authorized"}, {prefix + `"Status":"Canceled"}`, "", "failed"},
	} {
		response = tc.body
		got, code := g.prepare(ctx, req, "s", tc.ref, "")
		if tc.want == "" && code != 502 || tc.want != "" && (code != 200 || got.Status != tc.want) {
			t.Fatal(tc, got, code)
		}
	}
}

const barionStateBody = `{"PaymentId":"` + barionPaymentID + `","Status":"Authorized","Currency":"EUR","Total":3,"Transactions":[{"TransactionType":"Shop","TransactionId":"tx","Total":3}]}`

func TestBarionAuthorizationOperations(t *testing.T) {
	ctx := t.Context()
	g := mockBarion()
	captured := strings.Replace(barionStateBody, "Authorized", "Succeeded", 1)
	released := strings.Replace(captured, `"Total":3}]`, `"Total":3,"Status":"Reversed"}]`, 1)
	const success = `{"IsSuccessful":true}`
	var replies []string
	interceptCards(t, func(r *http.Request) string {
		if len(replies) == 0 {
			t.Fatal("unexpected request", r.URL.Path)
		}
		reply := replies[0]
		replies = replies[1:]
		return reply
	})
	if _, code := g.authorization(ctx, "", "invalid", "", "", nil); code != 400 {
		t.Fatal(code)
	}
	for _, tc := range []struct {
		name, action, key string
		amount            *float64
		replies           []string
		code              int
		status            string
	}{
		{"no key", "capture", "", nil, []string{barionStateBody}, 400, ""},
		{"captured", "capture", "k", nil, []string{captured}, 200, "captured"}, {"released", "cancel", "k", nil, []string{released}, 200, "released"},
		{"wrong state", "cancel", "k", nil, []string{captured}, 409, ""}, {"unknown", "unknown", "k", nil, []string{barionStateBody}, 400, ""},
		{"negative", "capture", "k", new(-1.0), []string{barionStateBody}, 400, ""}, {"over", "capture", "k", new(4.0), []string{barionStateBody}, 400, ""},
		{"allocation", "capture", "k", nil, []string{strings.Replace(barionStateBody, "Transactions", "ignored", 1)}, 400, ""},
		{"provider", "capture", "k", nil, []string{barionStateBody, "!"}, 502, ""}, {"refused", "cancel", "k", nil, []string{barionStateBody, "{}"}, 502, ""},
		{"reload", "capture", "k", new(2.0), []string{barionStateBody, success, "!"}, 502, ""},
		{"completed", "capture", "k", nil, []string{barionStateBody, success, captured}, 200, "captured"},
	} {
		replies = tc.replies
		got, code := g.authorization(ctx, "", barionPaymentID, tc.action, tc.key, tc.amount)
		if code != tc.code || got.Status != tc.status || len(replies) != 0 {
			t.Fatal(tc.name, got, code, len(replies))
		}
	}
}

func TestBarionRefundOperations(t *testing.T) {
	ctx := t.Context()
	g := mockBarion()
	if _, code := barionAllocation(nil, 0, ""); code != 400 {
		t.Fatal(code)
	}
	if _, code := barionAllocation([]barionTransaction{{Total: "-1"}}, 1, ""); code != 502 {
		t.Fatal(code)
	}
	zero := barionTransaction{TransactionType: "Shop", TransactionID: "zero", Total: "0"}
	if items, code := barionAllocation([]barionTransaction{zero}, 0, ""); code != 200 || len(items) != 1 {
		t.Fatal(items, code)
	}
	if items, code := barionAllocation([]barionTransaction{zero, {TransactionID: "ok", TransactionType: "Shop", Total: "2"}, zero}, 2, "key"); code != 200 || len(items) != 1 {
		t.Fatal(items, code)
	}
	var get, post string
	interceptCards(t, func(r *http.Request) string {
		if r.Method == "GET" {
			return get
		}
		if r.Header.Get("Idempotency-Key") == "" {
			t.Fatal("missing operation key")
		}
		return post
	})
	if _, code := g.refund(ctx, "", "lookup", 1, "", "key"); code != 503 {
		t.Fatal(code)
	}
	if _, code := g.refund(ctx, "", "", 0, "", "key"); code != 400 {
		t.Fatal(code)
	}
	if _, code := g.refund(ctx, "", "", 1, "", ""); code != 400 {
		t.Fatal(code)
	}
	captured := strings.Replace(barionStateBody, "Authorized", "Succeeded", 1)
	for _, tc := range []struct {
		read, write, currency string
		amount                float64
		want                  int
		status                string
	}{
		{"!", "", "", 1, 502, ""}, {barionStateBody, "", "", 1, 409, ""}, {captured, "", "", 4, 400, ""}, {captured, "!", "", 2, 502, ""},
		{captured, `{"RefundedTransactions":[{}]}`, "", 1, 502, ""},
		{captured, `{"RefundedTransactions":[{"Total":-1}]}`, "", 1, 502, ""},
		{captured, `{"RefundedTransactions":[{"Total":900000000000},{"Total":900000000000}]}`, "", 1, 502, ""},
		{captured, `{"RefundedTransactions":[{"Total":2,"Status":"Failed"}]}`, "eur", 2, 200, "failed"},
		{captured, `{"RefundedTransactions":[{"Total":2,"Status":"Succeeded"}]}`, "", 2, 200, "succeeded"},
	} {
		get, post = tc.read, tc.write
		got, code := g.refund(ctx, barionPaymentID, "", tc.amount, tc.currency, "key")
		if code != tc.want || got.Status != tc.status || code == 200 && (got.Currency != "EUR" || got.Amount != 2) {
			t.Fatal(tc, got, code)
		}
	}
}
