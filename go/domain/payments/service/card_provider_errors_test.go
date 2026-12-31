package service

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestStripeRegistrationReplies(t *testing.T) {
	ctx := t.Context()
	g := stripeProcessor{paymentGateway{provider: "stripe", endpoint: "https://stripe.test"}}
	var response, expire string
	interceptCards(t, func(r *http.Request) string {
		if strings.HasSuffix(r.URL.Path, "/expire") {
			return expire
		}
		return response
	})
	const creation = `{"id":"cs_setup","url":"https://checkout.stripe.com/pay","status":"open","expires_at":4102444800}`
	req := registrationRequest{ID: "reg", GatewayID: "cs_setup"}
	for _, bad := range []string{"!", strings.Replace(creation, "cs_setup", "..", 1), strings.Replace(creation, "cs_setup", "pi_other", 1), strings.Replace(creation, "open", "bad", 1), strings.Replace(creation, "4102444800", "0", 1)} {
		response = bad
		if _, code := g.startRegistration(ctx, req); code != 502 {
			t.Fatal(bad, code)
		}
	}
	for _, bad := range []registrationRequest{{ID: "reg", GatewayID: "/"}, {ID: "reg", GatewayID: "pi_other"}, {GatewayID: "cs_setup"}} {
		if _, code := g.registration(ctx, bad, false); code != 502 {
			t.Fatal(bad, code)
		}
	}
	for _, replace := range [][2]string{{"setup_intent", "ignored"}, {"seti_ok", "bad"}, {"cus_owner", "bad"}, {"payment_method", "ignored"}, {"pm_secret", "bad"}, {"4242", "42"}, {`"complete"`, `"other"`}} {
		response = strings.Replace(stripeCardResult, replace[0], replace[1], 1)
		if _, code := g.registration(ctx, req, false); code != 502 {
			t.Fatal(code, replace)
		}
	}
	response = "!"
	if _, code := g.registration(ctx, req, false); code != 502 {
		t.Fatal(code)
	}
	response = strings.Replace(stripeCardResult, `"complete"`, `"open"`, 1)
	if got, code := g.registration(ctx, req, false); code != 200 || got.Status != "pending" {
		t.Fatal(got, code)
	}
	for _, expire = range []string{"!", "{}", `{"id":"cs_setup","status":"open"}`} {
		if _, code := g.registration(ctx, req, true); code != 502 {
			t.Fatal(code, expire)
		}
	}
}

func TestBarionRegistrationReplies(t *testing.T) {
	ctx := t.Context()
	g := barionProcessor{paymentGateway{provider: "barion", endpoint: barionAPI, credential: "test"}}
	var response string
	interceptCards(t, func(*http.Request) string { return response })
	req := registrationRequest{ID: "reg", GatewayID: barionPaymentID, Reference: "ref"}
	for _, tc := range []struct {
		body string
		code int
	}{
		{"!", 504}, {strings.Replace(barionHosted, "Prepared", "Bad", 1), 502},
		{`{"PaymentRequestId":"other",` + barionHosted[1:], 502}, {`{"PaymentRequestId":"myscoutee:reg",` + barionHosted[1:], 200},
	} {
		response = tc.body
		if _, code := g.startRegistration(ctx, req); code != tc.code {
			t.Fatal(code, tc)
		}
	}
	response = "!"
	if _, code := g.registration(ctx, req, false); code != 502 {
		t.Fatal(code)
	}
	if g.completeChallenge(ctx, "invalid") != 409 {
		t.Fatal("invalid id")
	}
	for _, response = range []string{"!", `{"IsSuccessful":true}`, `{"PaymentId":"` + barionPaymentID + `"}`} {
		if g.completeChallenge(ctx, barionPaymentID) != 502 || g.releaseVerification(ctx, barionPaymentID) != 502 {
			t.Fatal(response)
		}
	}
	const state = `{"PaymentId":"%s","PaymentRequestId":"myscoutee:reg","PaymentType":"DelayedCapture","Status":"Succeeded","Transactions":[{"Status":"Reversed"}],"Currency":"EUR",%s"FundingSource":"%s","RecurrenceResult":"%s","FundingInformation":{"ProcessResult":"Successful","BankCard":{"MaskedPan":"0009"}}}`
	for _, tc := range []struct {
		amount, source, recurrence string
		code                       int
		token                      bool
	}{
		{"", "BankCard", "", 409, false}, {`"Total":2,`, "BankCard", "", 409, false}, {`"Total":0,`, "BankCard", "Successful", 200, true},
		{`"Total":0,`, "BankCard", "Failed", 200, false}, {`"Total":0,`, "Other", "", 200, false},
	} {
		response = fmt.Sprintf(state, barionPaymentID, tc.amount, tc.source, tc.recurrence)
		got, code := g.registration(ctx, req, false)
		if code != tc.code || (got.ProviderToken != "") != tc.token || code == 200 && got.Status != "completed" {
			t.Fatal(tc, got, code)
		}
	}
}
