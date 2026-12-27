package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
	"go.mongodb.org/mongo-driver/v2/bson"
)

type cardTransport func(*http.Request) string

func (f cardTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(f(req)))}, nil
}

func interceptCards(t *testing.T, f cardTransport) {
	t.Helper()
	previous := gatewayHTTP
	gatewayHTTP = &http.Client{Transport: f}
	t.Cleanup(func() { gatewayHTTP = previous })
}

const stripeCardResult = `{"id":"cs_setup","mode":"setup","client_reference_id":"reg","status":"complete","customer":"cus_owner","setup_intent":{"id":"seti_ok","status":"succeeded","customer":"cus_owner","payment_method":{"id":"pm_secret","type":"card","customer":"cus_owner","billing_details":{"name":"Alice"},"card":{"brand":"visa","last4":"4242","exp_month":10,"exp_year":2040}}}}`

func TestStripeHostedSetupAndReuse(t *testing.T) {
	g := stripeProcessor{paymentGateway{provider: "stripe", credential: "operator-secret", endpoint: "https://api.stripe.com", publicURL: "https://shop.example"}}
	calls := 0
	interceptCards(t, func(r *http.Request) string {
		calls++
		if r.Header.Get("Authorization") != "Bearer operator-secret" || r.Header.Get("Stripe-Version") != stripeVersion || r.URL.Host != "api.stripe.com" {
			t.Fatal("wrong Stripe credential or API version")
		}
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		check := func(key string, fields map[string]string) {
			t.Helper()
			if r.Header.Get("Idempotency-Key") != key {
				t.Errorf("unexpected idempotency key")
			}
			for k, v := range fields {
				if r.Form.Get(k) != v {
					t.Errorf("unexpected %s: %q", k, r.Form.Get(k))
				}
			}
		}
		switch r.Method + " " + r.URL.Path {
		case "POST /v1/checkout/sessions":
			check("myscoutee:registration:reg", map[string]string{"mode": "setup", "client_reference_id": "reg", "customer_creation": "always", "payment_method_types[0]": "card", "success_url": "https://shop.example/game?payment=success"})
			if !strings.HasPrefix(r.Form.Get("cancel_url"), "https://shop.example/api/payment-methods/hosted?cancel=") {
				t.Fatal("cancellation must return to the server")
			}
			for k := range r.Form {
				if strings.HasPrefix(k, "line_items") || k == "amount" {
					t.Fatal("setup included a charge")
				}
			}
			return fmt.Sprintf(`{"id":"cs_setup","status":"open","url":"https://checkout.stripe.com/c/pay/cs_setup","expires_at":%s}`, r.Form.Get("expires_at"))
		case "GET /v1/checkout/sessions/cs_setup":
			check("", map[string]string{"expand[]": "setup_intent.payment_method"})
			return stripeCardResult
		case "POST /v1/payment_intents":
			check("myscoutee:authorization:order", map[string]string{"customer": "cus_owner", "payment_method": "pm_secret", "amount": "1234", "currency": "eur", "confirm": "true"})
			return `{"id":"pi_capture","status":"succeeded","amount":1234,"currency":"eur"}`
		}
		t.Fatalf("unexpected Stripe request %s", r.URL.Path)
		return ""
	})
	start, code := g.startRegistration(t.Context(), registrationRequest{ID: "reg", Deadline: time.Now().Add(time.Minute)})
	if code != 200 || start.ID != "cs_setup" || start.Status != "pending" || start.URL == "" {
		t.Fatalf("start %d %+v", code, start)
	}
	card, code := g.registration(t.Context(), registrationRequest{ID: "reg", GatewayID: start.ID}, false)
	if code != 200 || card.Status != "completed" || card.Last4 != "4242" || card.ExpiryYear != 2040 || card.CardholderName != "Alice" {
		t.Fatalf("card %d %+v", code, card)
	}
	result, code := g.prepare(t.Context(), &dto.CheckoutRequest{TotalAmount: 12.34, Currency: "EUR"}, "order", card.ProviderToken, card.Customer)
	if code != 200 || result.Status != "captured" || result.Amount != 12.34 || calls != 3 {
		t.Fatalf("payment %d %+v", code, result)
	}
}

func TestStripeSetupBindsCardToSessionAndCustomer(t *testing.T) {
	for _, tc := range []struct {
		name, from, to, want string
		code                 int
	}{
		{"different owner", "reg", "other", "", 502}, {"different session", "cs_setup", "cs_other", "", 502},
		{"payment mode", "setup\",\"client", "payment\",\"client", "", 502},
		{"wrong customer", "cus_owner", "cus_other", "", 502}, {"wrong method owner", `"cus_owner","billing`, `"cus_other","billing`, "", 502},
		{"not a card", `"type":"card"`, `"type":"bank_account"`, "", 502},
		{"expired", "complete", "expired", "expired", 200}, {"awaiting action", "succeeded", "requires_action", "pending", 200},
		{"declined", "succeeded", "requires_payment_method", "failed", 200}, {"cancelled", "succeeded", "canceled", "cancelled", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			interceptCards(t, func(*http.Request) string { return strings.Replace(stripeCardResult, tc.from, tc.to, 1) })
			got, code := (stripeProcessor{paymentGateway{provider: "stripe", endpoint: "https://api.stripe.com"}}).registration(t.Context(), registrationRequest{ID: "reg", GatewayID: "cs_setup"}, false)
			if code != tc.code || got.Status != tc.want || got.Customer != "" || got.ProviderToken != "" {
				t.Fatalf("got %d %+v", code, got)
			}
		})
	}
}

func TestStripeCancelOnlyExpiresOpenSessions(t *testing.T) {
	interceptCards(t, func(r *http.Request) string {
		if r.Method == "GET" {
			return `{"id":"cs_setup","mode":"setup","client_reference_id":"reg","status":"open"}`
		}
		if r.URL.Path != "/v1/checkout/sessions/cs_setup/expire" || r.Header.Get("Idempotency-Key") != "myscoutee:cancel:reg" {
			t.Fatalf("unexpected cancel %s", r.URL)
		}
		return `{"id":"cs_setup","status":"expired"}`
	})
	g := stripeProcessor{paymentGateway{provider: "stripe", endpoint: "https://api.stripe.com"}}
	got, code := g.registration(t.Context(), registrationRequest{ID: "reg", GatewayID: "cs_setup"}, true)
	if code != 200 || got.Status != "cancelled" {
		t.Fatalf("%d %+v", code, got)
	}
}

const barionPaymentID = "ee849878-c554-ef11-8c0c-001dd8b71cc5"
const barionHosted = `{"PaymentId":"ee849878c554ef118c0c001dd8b71cc5","Status":"Prepared","GatewayUrl":"https://secure.barion.com/Pay?id=1"}`
const barionChallengeResult = `{"PaymentId":"ee849878c554ef118c0c001dd8b71cc5","Status":"Succeeded","RecurrenceResult":"ThreeDSAuthenticationRequired","ThreeDSAuthClientData":"challenge"}`

func TestBarionOneClickHandlesIssuerChallenge(t *testing.T) {
	g := barionProcessor{paymentGateway{provider: "barion", endpoint: "https://api.barion.com", credential: "pos-secret", merchant: "merchant@example.org", publicURL: "https://shop.example"}}
	req := dto.CheckoutRequest{Currency: "EUR", TotalAmount: 12.34, LineItems: []dto.CheckoutLineItem{{Label: "Workshop", Amount: 12.34}}}
	interceptCards(t, func(r *http.Request) string {
		var p struct {
			POSKey, RecurrenceID, RecurrenceType, PaymentRequestID, CallbackURL string
			InitiateRecurrence                                                  *bool
			TraceID                                                             *string
			Transactions                                                        []struct {
				Payee string
				Total float64
				Items []struct{ Description string }
			}
		}
		if r.URL.Path != "/v2/Payment/Start" || json.NewDecoder(r.Body).Decode(&p) != nil || p.POSKey != "pos-secret" || p.RecurrenceID != "token" || p.RecurrenceType != "OneClickPayment" || p.InitiateRecurrence == nil || *p.InitiateRecurrence || p.TraceID != nil || p.CallbackURL != "https://shop.example/api/payment/webhooks/barion" {
			t.Fatal("invalid Barion one-click request")
		}
		tx := p.Transactions[0]
		if tx.Payee != g.merchant || tx.Total != 12.34 || tx.Items[0].Description != "Workshop" {
			t.Fatal("invalid transaction")
		}
		return barionChallengeResult
	})
	next, code := g.prepare(t.Context(), &req, "second", "token", "")
	if code != 200 || next.Status != "customer_action_required" || next.Challenge != "challenge" || !strings.HasPrefix(next.ActionURL, "https://shop.example/api/payment-methods/hosted?key=") || strings.Contains(next.ActionURL, "challenge") {
		t.Fatalf("%d %+v", code, next)
	}
}

func TestCardResponsesHideProviderReferences(t *testing.T) {
	card := bson.M{"_id": "pm_local", "last4": "4242", "providerPaymentMethodRef": "token-private", "providerCustomerRef": "cus_private"}
	result := registrationDTO(bson.M{"status": "completed", "gatewayPaymentUrl": "private"}, card)
	data, err := json.Marshal(result)
	if err != nil || strings.Contains(string(data), "private") || !strings.Contains(string(data), "4242") {
		t.Fatalf("unsafe result %s", data)
	}
}

func TestRegistrationCannotFallBackToLiveOrDummy(t *testing.T) {
	t.Setenv("PAYMENT_SIMULATOR_ENABLED", "false")
	t.Setenv("PAYMENT_ENABLE_PAY", "false")
	for _, demo := range []bool{false, true} {
		if _, failure := BeginRegistration(t.Context(), nil, "member", demo, "stripe", "", "Kártyamentés"); failure == nil || failure.Status != 503 {
			t.Fatalf("demo %t: %+v", demo, failure)
		}
	}
	if _, _, failure := configuredProvider(t.Context(), nil, false, "stripe"); failure == nil || failure.Status != 503 {
		t.Fatal("live payment disabled")
	}
}

func TestStripeLostResponseUsesOriginalAuthorizationKey(t *testing.T) {
	calls := 0
	interceptCards(t, func(r *http.Request) string {
		calls++
		if r.Header.Get("Idempotency-Key") != "myscoutee:authorization:order" || r.FormValue("amount") != "1234" {
			t.Fatal("different authorization on retry")
		}
		if calls == 1 {
			return ""
		}
		return `{"id":"pi_capture","status":"succeeded","amount":1234,"currency":"eur"}`
	})
	g := stripeProcessor{paymentGateway{provider: "stripe", credential: "operator-key", endpoint: "https://api.stripe.com", publicURL: "https://shop.example"}}
	result, code := g.prepare(t.Context(), &dto.CheckoutRequest{TotalAmount: 12.34, Currency: "EUR"}, "order", "pm_test", "cus_owner")
	if code != 200 || calls != 2 || result.Status != "captured" {
		t.Fatalf("calls %d status %d %+v", calls, code, result)
	}
}

type holdGateway struct {
	registrationGateway
	released string
	status   int
}

func (g *holdGateway) releaseVerification(_ context.Context, id string) int {
	g.released = id
	return g.status
}

func TestVerificationReleaseIsIndependentOfProvider(t *testing.T) {
	for _, tc := range []struct {
		name, status  string
		disclosed     bool
		release, want int
		sent, final   string
	}{
		{"no hold", "completed", false, 200, 200, "", "completed"},
		{"unconfirmed", "pending", true, 200, 200, "", "pending"},
		{"undisclosed", "authorized", false, 200, 409, "", "authorized"},
		{"malformed card still released", "authorized", true, 200, 200, "ref", "completed"},
		{"failed release blocks save", "authorized", true, 502, 502, "ref", "authorized"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := &holdGateway{status: tc.release}
			result := gatewayRegistration{Provider: "other", ID: "ref", Status: tc.status}
			if code := finishVerification(t.Context(), g, &result, tc.disclosed); code != tc.want || result.Status != tc.final || g.released != tc.sent {
				t.Fatalf("release=%q status=%s code=%d", g.released, result.Status, code)
			}
		})
	}
	g := stripeProcessor{}
	result := gatewayRegistration{Status: "authorized"}
	if finishVerification(t.Context(), g, &result, true) != 409 {
		t.Fatal("missing release capability accepted")
	}
}

func TestBarionInitialCardStateMustMatchVerification(t *testing.T) {
	g := barionProcessor{paymentGateway{provider: "barion", endpoint: "https://api.barion.com", credential: "test"}}
	const state = `{"PaymentRequestId":"myscoutee:reg","PaymentType":"DelayedCapture","Status":"Authorized","Currency":"EUR","Total":1,"FundingSource":"BankCard","FundingInformation":{"ProcessResult":"Successful","BankCard":{"MaskedPan":"0009","ValidThruMonth":"3","ValidThruYear":"2038"}}}`
	for _, tc := range []struct {
		from, to string
		want     int
		token    string
	}{
		{"reg", "reg", 200, "reference"},
		{"reg", "another", 409, ""},
		{"DelayedCapture", "Immediate", 409, ""},
		{"EUR", "USD", 409, ""},
		{`"Total":1`, `"Total":0`, 409, ""},
		{"Successful", "Failed", 200, ""},
		{"0009", "0123456789", 200, ""},
		{"Authorized", "Expired", 200, ""},
		{"Authorized", "Canceled", 200, ""},
		{"Authorized", "Succeeded", 409, ""},
	} {
		t.Run(tc.to, func(t *testing.T) {
			interceptCards(t, func(r *http.Request) string {
				return `{"PaymentId":"` + barionPaymentID + `",` + strings.Replace(state[1:], tc.from, tc.to, 1)
			})
			card, code := g.registration(t.Context(), registrationRequest{ID: "reg", GatewayID: barionPaymentID, Reference: "reference"}, false)
			if code != tc.want || card.ProviderToken != tc.token {
				t.Fatalf("status %d token %q", code, card.ProviderToken)
			}
		})
	}
}

func TestBarionHostedURLMatchesAPIEnvironment(t *testing.T) {
	for _, tc := range []struct {
		api, target string
		want        int
	}{
		{barionAPI, "https://secure.barion.com", 200},
		{barionTestAPI, "https://secure.test.barion.com", 200},
		{barionAPI, "https://secure.test.barion.com", 502},
		{barionTestAPI, "https://secure.barion.com", 502},
		{barionTestAPI, "http://secure.test.barion.com", 502},
		{barionTestAPI, "https://secure.test.barion.com.example.org", 502},
		{barionTestAPI, "https://merchant@secure.test.barion.com", 502},
	} {
		t.Run(tc.api+" to "+tc.target, func(t *testing.T) {
			g := barionProcessor{paymentGateway{provider: "barion", endpoint: tc.api, publicURL: "https://shop.example", merchant: "merchant@example.org"}}
			interceptCards(t, func(r *http.Request) string {
				return strings.Replace(barionHosted, "https://secure.barion.com", tc.target, 1)
			})
			if _, code := g.startRegistration(t.Context(), registrationRequest{ID: "reg"}); code != tc.want {
				t.Errorf("registration %d", code)
			}
			if _, code := g.prepare(t.Context(), &dto.CheckoutRequest{TotalAmount: 1, Currency: "EUR"}, "session", "", ""); code != tc.want {
				t.Errorf("checkout %d", code)
			}
			if _, code := g.barionState(t.Context(), barionPaymentID); code != tc.want {
				t.Errorf("status %d", code)
			}
		})
	}
}

func TestInvalidBarionSandboxSettingDisablesGateway(t *testing.T) {
	t.Setenv("PAYMENT_BARION_SANDBOX", "treu")
	if g, code := resolveGateway(t.Context(), nil, false, "barion", true); g != nil || code != 503 {
		t.Fatal("invalid sandbox setting selected a gateway")
	}
}

func TestGatewayEndpointSeparatesDemoAndMerchantEnvironments(t *testing.T) {
	const sim = "http://payment-simulator:18082"
	for _, tc := range []struct {
		name, provider, sandbox, base string
		demo, enabled                 bool
		want                          string
		code                          int
	}{
		{"default", "barion", "", sim, false, true, "https://api.barion.com", 200},
		{"live", "barion", "false", sim, false, true, "https://api.barion.com", 200},
		{"sandbox", "barion", " true ", sim, false, true, "https://api.test.barion.com", 200},
		{"stripe", "stripe", "true", sim, false, true, "https://api.stripe.com", 200},
		{"unknown", "other", "", sim, false, true, "", 400},
		{"demo uses simulator", "barion", "true", sim, true, true, sim, 200},
		{"demo stripe", "stripe", "false", sim, true, true, sim, 200},
		{"disabled simulator", "barion", "true", sim, true, false, "", 503},
		{"production URL in demo", "barion", "false", barionAPI, true, true, "", 503},
		{"external sandbox in demo", "barion", "true", barionTestAPI, true, true, "", 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PAYMENT_BARION_SANDBOX", tc.sandbox)
			t.Setenv("PAYMENT_SIMULATOR_ENABLED", "true")
			prefix := "PAYMENT_" + strings.ToUpper(tc.provider) + "_"
			t.Setenv(prefix+"TEST_GATEWAY_ENABLED", fmt.Sprint(tc.enabled))
			t.Setenv(prefix+"API_BASE_URL", tc.base)
			if endpoint, code := gatewayEndpoint(tc.provider, tc.demo); endpoint != tc.want || code != tc.code {
				t.Fatalf("endpoint %q, status %d", endpoint, code)
			}
		})
	}
	g := barionProcessor{paymentGateway{endpoint: sim}}
	if g.hostedOrigin() != "" {
		t.Fatal("demo trusted a merchant checkout")
	}
}

func TestRegistrationNoticeBeforeConsent(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	future := now.Add(time.Minute).Format(time.RFC3339)
	const redirect = "https://secure.test.barion.com/Pay?id=1"
	for _, tc := range []struct {
		name, deadline, redirect string
		hold                     any
		status                   int
		show                     bool
	}{
		{"without hold", future, redirect, nil, 200, false},
		{"hold amount", future, redirect, bson.M{"amount": 1.0, "currency": "EUR"}, 200, true},
		{"expired", now.Format(time.RFC3339), redirect, nil, 410, false},
		{"invalid deadline", "", redirect, nil, 410, false},
		{"no checkout URL", future, "", nil, 410, false},
		{"missing currency", future, redirect, bson.M{"amount": 1}, 503, false},
		{"invalid amount", future, redirect, bson.M{"amount": "one", "currency": "EUR"}, 503, false},
		{"negative amount", future, redirect, bson.M{"amount": -1, "currency": "EUR"}, 503, false},
		{"malformed hold", future, redirect, "unreadable", 503, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := bson.M{"gatewayRedirectUrl": tc.redirect, "expiresAtIso": tc.deadline, "verificationHold": tc.hold, "gatewayChallenge": "secret"}
			got, code := registrationNotice(row, now)
			if code != tc.status || got.Redirect != "" || got.Challenge != "" || (got.Hold != nil) != tc.show {
				t.Fatalf("notice %d %+v", code, got)
			}
			if tc.show && (got.Hold.Amount != 1 || got.Hold.Currency != "EUR" || got.Hold.Simulated) {
				t.Fatalf("changed notice %+v", got.Hold)
			}
		})
	}
}

func TestDemoGatewayUsesOnlyConnectedSimulatorCredentials(t *testing.T) {
	const sim = "http://payment-simulator:18082"
	t.Setenv("PAYMENT_SIMULATOR_ENABLED", "true")
	t.Setenv("PAYMENT_SIMULATOR_BASE_URL", sim)
	t.Setenv("PAYMENT_SIMULATOR_API_KEY", "sk_test_sim")
	t.Setenv("PAYMENT_SIMULATOR_REGISTRATION_CALLBACK_URL", "http://server/callback")
	t.Setenv("PAYMENT_SIMULATOR_APPLICATION_BASE_URL", "http://localhost/")
	t.Setenv("PAYMENT_SIMULATOR_BARION_MERCHANT_ACCOUNT", "demo@example.org")
	t.Setenv("PAYMENT_BARION_SANDBOX", "true")
	for _, provider := range []string{"STRIPE", "BARION"} {
		t.Setenv("PAYMENT_"+provider+"_TEST_GATEWAY_ENABLED", "true")
		t.Setenv("PAYMENT_"+provider+"_API_BASE_URL", sim)
	}
	for _, tc := range []struct {
		name, provider, config string
		want                   int
	}{
		{"stripe", "stripe", `{"provider":"stripe","connected":true,"credential":"sk_test_card"}`, 200},
		{"barion", "barion", `{"provider":"barion","connected":true,"credential":"demo-pos"}`, 200},
		{"disconnected", "barion", `{"provider":"barion","connected":false,"credential":"demo-pos"}`, 503},
		{"stale provider", "stripe", `{"provider":"barion","connected":true,"credential":"demo-pos"}`, 503},
		{"wrong key type", "stripe", `{"provider":"stripe","connected":true,"credential":"other"}`, 503},
		{"missing key", "barion", `{"provider":"barion","connected":true}`, 503},
		{"malformed configuration", "stripe", "", 502},
	} {
		t.Run(tc.name, func(t *testing.T) {
			previous := simulator
			t.Cleanup(func() { simulator = previous })
			simulator = &http.Client{Transport: cardTransport(func(req *http.Request) string {
				if req.URL.String() != sim+"/myscoutee/v1/configuration" || req.Header.Get("Authorization") != "Bearer sk_test_sim" {
					t.Fatal("demo configuration requested outside simulator")
				}
				return tc.config
			})}
			g, code := resolveGateway(t.Context(), nil, true, tc.provider, true)
			if code != tc.want {
				t.Fatalf("status %d", code)
			}
			if code != 200 {
				if g != nil {
					t.Fatal("unavailable simulator returned a processor")
				}
				return
			}
			switch processor := g.(type) {
			case stripeProcessor:
				if processor.endpoint != sim || processor.credential != "sk_test_card" {
					t.Fatal("wrong Stripe simulator")
				}
			case barionProcessor:
				if processor.endpoint != sim || processor.credential != "demo-pos" || processor.merchant != "demo@example.org" {
					t.Fatal("wrong Barion simulator")
				}
			default:
				t.Fatal("missing simulator")
			}
		})
	}
}
