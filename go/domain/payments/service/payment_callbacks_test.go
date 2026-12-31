package service

import (
	"crypto/hmac"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestStripeEventDispatch(t *testing.T) {
	ctx := t.Context()
	t.Setenv("PAYMENT_STRIPE_WEBHOOK_SECRET", "")
	if stripeSignatureValid(nil, "", false) {
		t.Fatal("empty secret")
	}
	t.Setenv("PAYMENT_STRIPE_WEBHOOK_SECRET", "fixture")
	const event = `{"api_version":"2023-10-16","id":"evt","data":{"object":{"object":"payment_intent","id":"pi","amount":100,"currency":"EUR","status":"succeeded"}}}`
	for _, tc := range []struct {
		body   string
		status int
	}{
		{"!", 400}, {"{}", 200}, {`{"api_version":"2023-10-16"}`, 200},
		{strings.Replace(event, "100", "[]", 1), 400}, {strings.Replace(event, "EUR", "invalid", 1), 502}, {event, 503},
	} {
		at := time.Now().Unix()
		mac := hmac.New(sha256.New, []byte("fixture"))
		fmt.Fprintf(mac, "%d.%s", at, tc.body)
		header := fmt.Sprintf("t=%d,t=ignored,v1=%x", at, mac.Sum(nil))
		if _, code := StripeWebhook(ctx, testdb.Offline(t, testdb.Failure()).DB, false, []byte(tc.body), header); code != tc.status {
			t.Fatal(tc, code)
		}
	}
}

func TestBarionCallbackRouting(t *testing.T) {
	ctx := t.Context()
	none, fail := payRows(), testdb.Failure()
	t.Setenv("PAYMENT_BARION_SANDBOX", "false")
	t.Setenv("PAYMENT_BARION_API_KEY", "test")
	t.Setenv("PAYMENT_SIMULATOR_ENABLED", "false")
	if _, code := BarionWebhook(ctx, nil, true, barionPaymentID); code != 503 {
		t.Fatal(code)
	}
	for _, tc := range []struct {
		steps []bson.D
		want  int
	}{
		{[]bson.D{fail}, 503}, {[]bson.D{payRows(bson.M{"status": "pending"}), fail}, 503},
		{[]bson.D{none, fail}, 503}, {[]bson.D{none, none, fail}, 503}, {[]bson.D{none, none, payRows(bson.M{"provider": "stripe"})}, 409},
		{[]bson.D{none, none, payRows(bson.M{"provider": "barion"}), testdb.Written(0)}, 429},
	} {
		if _, code := BarionWebhook(ctx, testdb.Offline(t, tc.steps...).DB, false, barionPaymentID); code != tc.want {
			t.Fatal(tc, code)
		}
	}
	response := "!"
	interceptCards(t, func(*http.Request) string { return response })
	if _, code := BarionWebhook(ctx, testdb.Offline(t, none, none, none).DB, false, barionPaymentID); code != 502 {
		t.Fatal(code)
	}
	interceptSimulator(t, func(*http.Request) string { return `{"provider":"barion","connected":true,"credential":"test"}` })
	t.Setenv("PAYMENT_BARION_TEST_GATEWAY_ENABLED", "true")
	t.Setenv("PAYMENT_BARION_API_BASE_URL", "http://payment-simulator")
	response = barionStateBody
	if _, code := BarionWebhook(ctx, testdb.Offline(t, fail).DB, true, barionPaymentID); code != 503 {
		t.Fatal(code)
	}
}

func TestWebhookRedeliveryAndFulfillment(t *testing.T) {
	ctx := t.Context()
	fail, ok := testdb.Failure(), testdb.Written(1)
	for _, tc := range []struct {
		status, fulfillment, kind string
		code                      int
		book                      bool
	}{
		{"authorized", "", "", 200, false}, {"captured", "succeeded", "", 200, false}, {"captured", "failed", "", 503, false},
		{"captured", "", "client", 200, false}, {"captured", "", "event", 200, true},
	} {
		row := bson.M{"_id": "p", "provider": "stripe", "status": tc.status, "fulfillmentStatus": tc.fulfillment, "fulfillmentKind": tc.kind, "processedGatewayEventIds": bson.A{"event"}}
		got, code := applyWebhook(ctx, testdb.Offline(t, payRows(row), fail).DB, true, "session", authorizationResult{Provider: "stripe"}, "event")
		if code != tc.code || (got != nil) != tc.book {
			t.Fatal(tc, code, got)
		}
	}
	payment := payRows(bson.M{"_id": "p", "status": "captured"})
	for _, tc := range []struct {
		accepted bool
		steps    []bson.D
		want     int
	}{
		{false, []bson.D{fail}, 503}, {false, []bson.D{payRows(bson.M{"status": "pending"})}, 200},
		{false, []bson.D{payRows(bson.M{"status": "captured", "fulfillmentStatus": "succeeded"})}, 200},
		{true, []bson.D{payment, ok}, 200}, {false, []bson.D{payment, testdb.Written(0)}, 409}, {false, []bson.D{payment, ok, fail}, 503},
	} {
		db := testdb.Offline(t, tc.steps...)
		if code := FinishWebhook(ctx, db.DB, true, "p", tc.accepted); code != tc.want || len(db.Commands) != len(tc.steps) {
			t.Fatal(tc, code, len(db.Commands))
		}
		if tc.accepted && db.Commands[1].Lookup("updates", "0", "u", "fulfillmentStatus").StringValue() != "succeeded" {
			t.Fatal(db.Commands)
		}
	}
}

func TestLiveAuthorizationErrors(t *testing.T) {
	ctx := t.Context()
	fail, ok := testdb.Failure(), testdb.Written(1)
	config := payRows(operatorConfigurationRow(t, "barion"))
	if err := refreshLiveAuthorization(ctx, nil, nil); err != nil {
		t.Fatal(err)
	}
	prev := gatewayHTTP
	t.Cleanup(func() { gatewayHTTP = prev })
	for _, tc := range []struct {
		steps  []bson.D
		status int
		body   string
		failed bool
	}{
		{[]bson.D{fail}, 0, "", true}, {[]bson.D{config, testdb.Written(0)}, 0, "", false}, {[]bson.D{config, fail}, 0, "", true},
		{[]bson.D{config, ok}, 429, "", false}, {[]bson.D{config, ok}, 500, "", true},
		{[]bson.D{config, ok}, 200, strings.Replace(barionStateBody, "Authorized", "Waiting", 1), false},
		{[]bson.D{config, ok, fail}, 200, barionStateBody, true},
	} {
		gatewayHTTP = &http.Client{Transport: paymentResponse(func(*http.Request) (*http.Response, error) {
			if tc.status == 0 {
				t.Fatal("unexpected state lookup")
			}
			return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
		})}
		row := bson.M{"gatewayAuthorizationId": barionPaymentID, "provider": "barion"}
		if err := refreshLiveAuthorization(ctx, testdb.Offline(t, tc.steps...).DB, row); (err != nil) != tc.failed {
			t.Fatal(tc, err)
		}
	}
}

func TestHostedPaymentErrors(t *testing.T) {
	ctx := t.Context()
	t.Setenv("PAYMENT_ENABLE_PAY", "false")
	for _, key := range []string{"", strings.Repeat("a", 65), offlineActionKey} {
		if _, code := HostedPayment(ctx, nil, key, false); code != 404 {
			t.Fatal(code)
		}
		if code := CancelHostedRegistration(ctx, nil, key); code != 404 {
			t.Fatal(code)
		}
	}
	fail, ok := testdb.Failure(), testdb.Written(1)
	stripe := payRows(operatorConfigurationRow(t, "stripe"))
	barion := payRows(operatorConfigurationRow(t, "barion"))
	if code := CancelHostedRegistration(ctx, testdb.Offline(t, fail).DB, offlineActionKey); code != 503 {
		t.Fatal(code)
	}
	row := func(provider string) bson.D {
		return payRows(bson.M{"provider": provider, "gatewayAuthorizationId": barionPaymentID, "createdDate": time.Now().UTC().Format(time.RFC3339)})
	}
	response := `{"PaymentId":"` + barionPaymentID + `","IsSuccessful":true}`
	interceptCards(t, func(*http.Request) string { return response })
	for _, tc := range []struct {
		steps []bson.D
		want  int
	}{
		{[]bson.D{fail}, 503}, {[]bson.D{payRows(bson.M{})}, 410}, {[]bson.D{row("stripe"), fail}, 503},
		{[]bson.D{row("stripe"), stripe}, 409}, {[]bson.D{row("barion"), barion, payRows(bson.M{}), fail}, 503},
		{[]bson.D{row("barion"), barion, payRows(bson.M{}), ok, fail}, 502},
	} {
		if _, code := hostedChallenge(ctx, testdb.Offline(t, tc.steps...).DB, offlineActionKey, true); code != tc.want {
			t.Fatal(tc, code)
		}
	}
	response = "{}"
	if _, code := hostedChallenge(ctx, testdb.Offline(t, row("barion"), barion, payRows(bson.M{})).DB, offlineActionKey, true); code != 502 {
		t.Fatal(code)
	}
}
