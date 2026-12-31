package service

import (
	"context"
	"math"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
)

func TestStripeAuthorizationStates(t *testing.T) {
	for _, tc := range []struct {
		intent stripeIntent
		status string
	}{
		{stripeIntent{ID: "id", Currency: "EUR", Status: "requires_action"}, "customer_action_required"},
		{stripeIntent{ID: "id", Currency: "EUR", Status: "canceled", CancellationReason: "abandoned"}, "expired"},
		{stripeIntent{ID: "id", Currency: "EUR", Status: "requires_payment_method"}, "authorization_pending"},
		{stripeIntent{ID: "id", Currency: "EUR", Status: "requires_payment_method", LastPaymentError: &struct{}{}}, "failed"},
	} {
		got, code := tc.intent.authorization("session")
		if code != 200 || got.Status != tc.status {
			t.Fatal(got, code)
		}
	}
	for _, i := range []stripeIntent{{ID: "id"}, {Currency: "EUR"}} {
		if _, code := i.authorization(""); code != 502 {
			t.Fatal(i)
		}
	}
	if _, ok := stripeMinor(math.NaN(), "EUR"); ok {
		t.Fatal("NaN accepted")
	}
}

func TestStripeCheckout(t *testing.T) {
	ctx := t.Context()
	g := stripeProcessor{paymentGateway{provider: "stripe", endpoint: "https://stripe.test", publicURL: "https://shop.test"}}
	var response string
	var form url.Values
	calls := 0
	interceptCards(t, func(r *http.Request) string {
		calls++
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		form = r.Form
		return response
	})
	if (stripeProcessor{}).stripe(ctx, "", nil, "", nil) != 503 || g.stripe(ctx, "", url.Values{}, "", nil) != 400 {
		t.Fatal("invalid provider or key")
	}
	req := &dto.CheckoutRequest{TotalAmount: 3, Currency: "EUR", LineItems: []dto.CheckoutLineItem{{Amount: 2, Label: "Book", Currency: "EUR"}, {Amount: 1, Label: "Ride", Detail: "One seat", Currency: "EUR"}}}
	if _, code := g.prepare(ctx, req, "", "", ""); code != 400 {
		t.Fatal(code)
	}
	if _, code := (stripeProcessor{}).prepare(ctx, req, "s", "", ""); code != 400 {
		t.Fatal(code)
	}
	live := g
	live.endpoint = "https://api.stripe.com"
	if _, code := live.prepare(ctx, req, "s", "pm", ""); code != 409 {
		t.Fatal(code)
	}
	if _, code := g.prepare(ctx, &dto.CheckoutRequest{}, "s", "pm", ""); code != 400 {
		t.Fatal(code)
	}
	if _, code := g.prepare(ctx, &dto.CheckoutRequest{LineItems: []dto.CheckoutLineItem{{}}}, "s", "", ""); code != 400 {
		t.Fatal(code)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, code := g.prepare(cancelled, req, "s", "pm", ""); code != 504 || calls != 1 {
		t.Fatal(code, calls)
	}
	for _, response = range []string{"!", "{}", `{"id":"cs"}`} {
		if _, code := g.prepare(ctx, req, "s", "", ""); code != 502 {
			t.Fatal(code, response)
		}
	}
	response = `{"id":"cs","url":"https://checkout.stripe.com/ok","payment_intent":"pi"}`
	got, code := g.prepare(ctx, req, "s", "", "")
	if code != 200 || got.CheckoutID != "cs" || got.AuthorizationID != "pi" || form.Get("line_items[1][price_data][product_data][description]") != "One seat" || form.Get("line_items[0][price_data][unit_amount]") != "200" || form.Get("payment_intent_data[metadata][checkout_session_id]") != "s" {
		t.Fatal(got, code, form)
	}
}

func TestStripeIntentUpdates(t *testing.T) {
	g := stripeProcessor{paymentGateway{provider: "stripe", endpoint: "https://stripe.test"}}
	const intent = `{"id":"pi","amount":300,"currency":"EUR","status":"requires_capture"}`
	var read, update string
	interceptCards(t, func(r *http.Request) string {
		if r.Method == "POST" {
			return update
		}
		return read
	})
	for _, tc := range []struct {
		id, op, read, update string
		amt                  *float64
		want                 int
	}{
		{"..", "", "", "", nil, 400}, {"pi", "", "!", "", nil, 502}, {"pi", "", "{}", "", nil, 502}, {"pi", "", intent, "", nil, 200},
		{"pi", "capture", intent, intent, nil, 200}, {"pi", "capture", intent, "", new(math.Inf(1)), 400},
		{"pi", "cancel", intent, "{}", nil, 502}, {"pi", "other", intent, "", nil, 400},
	} {
		read, update = tc.read, tc.update
		got, code := g.authorization(t.Context(), "cs", tc.id, tc.op, "key", tc.amt)
		if code != tc.want || code == 200 && got.Amount != 3 {
			t.Fatal(tc, got, code)
		}
	}
}

func TestStripeRefundValidation(t *testing.T) {
	g := stripeProcessor{paymentGateway{provider: "stripe", endpoint: "https://stripe.test"}}
	const valid = `{"id":"re","currency":"EUR","payment_intent":"pi","amount":125,"status":"succeeded"}`
	var response string
	interceptCards(t, func(*http.Request) string { return response })
	for _, tc := range []struct {
		id, refund, currency string
		amount               float64
		response             string
		want                 int
	}{
		{"pi", "", "", 1, "", 400}, {"pi", "", "USD", 0, "", 400}, {"/", "", "USD", 1, "", 400}, {"pi", "/", "USD", 1, "", 400},
		{"pi", "re", "", 0, "{}", 502}, {"pi", "re", "", 0, `{"currency":"EUR"}`, 502}, {"pi", "re", "", 0, `{"id":"re","currency":"EUR"}`, 502},
		{"pi", "other", "", 0, valid, 502}, {"other", "re", "", 0, valid, 502}, {"", "re", "", 0, valid, 200},
		{"pi", "re", "", 0, strings.Replace(valid, "succeeded", "failed", 1), 200},
	} {
		response = tc.response
		got, code := g.refund(t.Context(), tc.id, tc.refund, tc.amount, tc.currency, "key")
		if code != tc.want || code == 200 && (got.Amount != 1.25 || got.RefundID != "re") {
			t.Fatal(tc, got, code)
		}
	}
}
