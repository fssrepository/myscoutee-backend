//go:build integration

package service

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func operatorShop(t *testing.T, provider string) *mongo.Database {
	t.Helper()
	configuration := operatorConfigurationRow(t, provider)
	db := testdb.Open(t)
	testdb.Insert(t, db, "paymentProviders", bson.M{"_id": "stripe", "enabled": true, "label": "Stripe"}, bson.M{"_id": "barion", "enabled": true, "label": "Barion"})
	testdb.Insert(t, db, "deploymentConfigurations", configuration)
	testdb.Insert(t, db, "users", bson.M{"userId": "alice"})
	return db
}

func TestOperatorStripeRegistrationAndPayment(t *testing.T) {
	db := operatorShop(t, "stripe")
	ctx := t.Context()
	var id string
	calls := 0
	interceptCards(t, func(r *http.Request) string {
		calls++
		if r.Header.Get("Authorization") != "Bearer operator-key" || r.URL.Host != "api.stripe.com" {
			t.Fatal("wrong gateway")
		}
		switch r.URL.Path {
		case "/v1/checkout/sessions":
			id = r.FormValue("client_reference_id")
			return fmt.Sprintf(`{"id":"cs_setup","status":"open","url":"https://checkout.stripe.com/c/pay/cs_setup","expires_at":%d}`, time.Now().Add(time.Hour).Unix())
		case "/v1/checkout/sessions/cs_setup":
			return strings.Replace(stripeCardResult, `"reg"`, `"`+id+`"`, 1)
		case "/v1/payment_intents":
			if r.FormValue("customer") != "cus_owner" || r.FormValue("payment_method") != "pm_secret" {
				t.Fatal("wrong customer or card")
			}
			return `{"id":"pi_capture","status":"succeeded","amount":1234,"currency":"eur"}`
		}
		t.Fatalf("unexpected request %s", r.URL.Path)
		return ""
	})
	page, code := SavedCards(ctx, db, "alice", false, 0, 6)
	if code != 200 || page["canAdd"] != true {
		t.Fatalf("page %d %+v", code, page)
	}
	if _, failure := BeginRegistration(ctx, db, "alice", false, "barion", "", "Kártyamentés"); failure == nil || failure.CurrentProvider == nil || *failure.CurrentProvider != "stripe" {
		t.Fatalf("stale provider accepted %+v", failure)
	}
	reg, failure := BeginRegistration(ctx, db, "alice", false, "stripe", "", "Kártyamentés")
	if failure != nil || reg["status"] != "pending" || reg["id"] != id || id == "" {
		t.Fatalf("registration %+v %+v", reg, failure)
	}
	if _, code := CardRegistration(ctx, db, "bob", id, false, nil, true); code != 404 {
		t.Fatalf("other user cancelled setup %d", code)
	}
	if _, failure := BeginRegistration(ctx, db, "alice", false, "stripe", "", "Kártyamentés"); failure == nil || failure.Status != 409 {
		t.Fatalf("duplicate setup %+v", failure)
	}
	key := hostedKey(t, reg["paymentUrl"].(*string))
	if _, code := HostedPayment(ctx, db, key, false); code != 200 {
		t.Fatal(code)
	}
	if action, code := HostedPayment(ctx, db, key, true); code != 200 || action.Redirect != "https://checkout.stripe.com/c/pay/cs_setup" || action.Hold != nil {
		t.Fatalf("hosted %d %+v", code, action)
	}
	var method string
	for range 2 {
		result, code := CardRegistration(ctx, db, "alice", id, false, nil, false)
		if code != 200 || result["status"] != "completed" || result["paymentUrl"] != nil {
			t.Fatalf("refresh %d %+v", code, result)
		}
		masked := result["paymentMethod"].(bson.M)
		if masked["last4"] != "4242" || masked["providerCustomerRef"] != nil || masked["providerPaymentMethodRef"] != nil {
			t.Fatal("mask failed")
		}
		method = text(masked, "id")
	}
	page, code = SavedCards(ctx, db, "alice", false, 0, 6)
	if code != 200 || page["total"] != 1 || calls != 2 {
		t.Fatalf("duplicate registration %d %+v", calls, page)
	}
	req := dto.CheckoutRequest{SourceID: "event", TotalAmount: 12.34, Currency: "EUR", PaymentMethodID: method}
	if _, failure := AuthorizeCheckout(ctx, db, bson.M{"userId": "bob"}, false, req, "stripe", "", "event_join"); failure == nil {
		t.Fatal("other user paid with card")
	}
	for range 2 {
		pay, failure := AuthorizeCheckout(ctx, db, bson.M{"userId": "alice"}, false, req, "stripe", "", "event_join")
		if failure != nil || pay.Status != "captured" || calls != 3 {
			t.Fatalf("payment %+v %+v %d", pay, failure, calls)
		}
	}
	if _, err := db.Collection("deploymentConfigurations").UpdateOne(ctx, bson.M{}, bson.M{"$unset": bson.M{"payment.credentialEnvelope": ""}}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PAYMENT_STRIPE_API_KEY", "unused")
	if _, failure := BeginRegistration(ctx, db, "alice", false, "stripe", "", "Kártyamentés"); failure == nil || failure.Status != 503 || calls != 3 {
		t.Fatal("used missing or fallback key")
	}
}

func TestLostBarionChargeResponseWaitsForVerifiedCallback(t *testing.T) {
	db := operatorShop(t, "barion")
	ctx := t.Context()
	testdb.Insert(t, db, cards, bson.M{"_id": "pm_local", "userId": "alice", "status": "active", "expiryKey": 204008, "provider": "barion", "providerPaymentMethodRef": "token"})
	var requestID string
	starts := 0
	interceptCards(t, func(r *http.Request) string {
		if r.Method == "POST" {
			starts++
			var request struct{ PaymentRequestID string }
			if json.NewDecoder(r.Body).Decode(&request) != nil {
				t.Fatal("invalid start")
			}
			requestID = request.PaymentRequestID
			return ""
		}
		return fmt.Sprintf(`{"PaymentId":%q,"PaymentRequestId":%q,"Status":"Succeeded","Currency":"EUR","Total":12.34}`, barionPaymentID, requestID)
	})
	user := bson.M{"userId": "alice"}
	req := dto.CheckoutRequest{SourceID: "event", TotalAmount: 12.34, Currency: "EUR", PaymentMethodID: "pm_local"}
	if _, failure := AuthorizeCheckout(ctx, db, user, false, req, "barion", "", "event_join"); failure == nil || failure.Status != 504 {
		t.Fatalf("lost response %+v", failure)
	}
	pending, failure := AuthorizeCheckout(ctx, db, user, false, req, "barion", "", "event_join")
	if failure != nil || pending.Status != "authorization_pending" || starts != 1 {
		t.Fatal("retry triggered a second charge")
	}
	payment, code := BarionWebhook(ctx, db, false, barionPaymentID)
	if code != 200 || payment["status"] != "captured" || payment["checkoutSessionId"] != pending.ID {
		t.Fatalf("callback %d %+v", code, payment)
	}
}

func hostedKey(t *testing.T, target *string) string {
	t.Helper()
	if target == nil {
		t.Fatal("missing hosted URL")
	}
	u, err := url.Parse(*target)
	if err != nil || u.Host != "shop.example" || u.Path != "/api/payment-methods/hosted" || u.Query().Get("key") == "" {
		t.Fatalf("unexpected URL %s", *target)
	}
	return u.Query().Get("key")
}

func TestOperatorBarionVerificationHoldAndOneClick(t *testing.T) {
	for _, tc := range []struct{ mode, api, origin string }{
		{"false", "api.barion.com", "https://secure.barion.com"},
		{"true", "api.test.barion.com", "https://secure.test.barion.com"},
	} {
		t.Run(tc.api, func(t *testing.T) {
			db := operatorShop(t, "barion")
			t.Setenv("PAYMENT_BARION_SANDBOX", tc.mode)
			verifyOperatorBarion(t, db, tc.api, tc.origin)
		})
	}
}

func verifyOperatorBarion(t *testing.T, db *mongo.Database, api, origin string) {
	ctx := t.Context()
	var ref, token string
	starts, releases, completions := 0, 0, 0
	interceptCards(t, func(r *http.Request) string {
		if r.URL.Host != api {
			t.Fatal("wrong gateway")
		}
		if r.Method == "GET" {
			if r.Header.Get("x-pos-key") != "operator-key" {
				t.Fatal("wrong key")
			}
			id := strings.Split(r.URL.Path, "/")[3]
			if id == barionPaymentID {
				return fmt.Sprintf(`{"PaymentId":%q,"PaymentRequestId":%q,"PaymentType":"DelayedCapture","Status":"Authorized","Currency":"EUR","Total":1,"FundingSource":"BankCard","FundingInformation":{"ProcessResult":"Successful","BankCard":{"MaskedPan":"0425","BankCardType":"Visa","ValidThruMonth":"08","ValidThruYear":"2040"}}}`, id, ref)
			}
			return fmt.Sprintf(`{"PaymentId":%q,"PaymentRequestId":%q,"Status":"Succeeded","Currency":"EUR","Total":12.34}`, id, ref)
		}
		var p map[string]any
		if json.NewDecoder(r.Body).Decode(&p) != nil || p["POSKey"] != "operator-key" {
			t.Fatal("wrong merchant key")
		}
		switch r.URL.Path {
		case "/v2/Payment/Start":
			starts++
			ref = p["PaymentRequestId"].(string)
			if p["TraceId"] != nil || p["RecurrenceType"] != "OneClickPayment" {
				t.Fatal("wrong one-click fields")
			}
			if starts == 1 {
				token = p["RecurrenceId"].(string)
				tx := p["Transactions"].([]any)[0].(map[string]any)
				if token == "" || p["InitiateRecurrence"] != true || p["PaymentType"] != "DelayedCapture" || p["DelayedCapturePeriod"] != "0.00:01:00" || tx["Total"] != 1.0 || p["Currency"] != "EUR" {
					t.Fatal("wrong verification hold")
				}
				return strings.Replace(barionHosted, "https://secure.barion.com", origin, 1)
			}
			if p["InitiateRecurrence"] != false || p["RecurrenceId"] != token || p["PaymentType"] != "Immediate" {
				t.Fatal("wrong saved card")
			}
			return strings.Replace(barionChallengeResult, "ee849878", "11111111", 1)
		case "/v2/Payment/CancelAuthorization":
			releases++
			if p["PaymentId"] != barionPaymentID {
				t.Fatal("wrong release")
			}
			return fmt.Sprintf(`{"PaymentId":%q,"IsSuccessful":true}`, barionPaymentID)
		case "/v2/Payment/Complete":
			completions++
			if p["PaymentId"] != "11111111-c554-ef11-8c0c-001dd8b71cc5" {
				t.Fatal("wrong challenge")
			}
			return `{"PaymentId":"11111111c554ef118c0c001dd8b71cc5","IsSuccessful":true}`
		default:
			t.Fatalf("unexpected request %s", r.URL.Path)
		}
		return ""
	})
	reg, failure := BeginRegistration(ctx, db, "alice", false, "barion", "", "Kártyamentés")
	if failure != nil || reg["status"] != "pending" || reg["verificationHold"] == nil {
		t.Fatalf("registration %+v %+v", reg, failure)
	}
	key := hostedKey(t, reg["paymentUrl"].(*string))
	if _, code := HostedPayment(ctx, db, "invalid", true); code != 404 {
		t.Fatal("invalid link accepted")
	}
	action, code := HostedPayment(ctx, db, key, false)
	if code != 200 || action.Hold == nil || action.Hold.Amount != 1 || action.Hold.Currency != "EUR" || action.Redirect != "" {
		t.Fatalf("advance notice %d %+v", code, action)
	}
	if page, code := CardRegistration(ctx, db, "alice", text(reg, "id"), false, nil, false); code != 200 || page["status"] != "pending" || releases != 0 {
		t.Fatal("processed before consent")
	}
	initial := os.Getenv("PAYMENT_BARION_SANDBOX")
	t.Setenv("PAYMENT_BARION_SANDBOX", fmt.Sprint(initial != "true"))
	if _, code := HostedPayment(ctx, db, key, true); code != 409 {
		t.Fatalf("cross-environment handoff returned %d", code)
	}
	t.Setenv("PAYMENT_BARION_SANDBOX", initial)
	if action, code := HostedPayment(ctx, db, key, true); code != 200 || action.Redirect != origin+"/Pay?id=1" {
		t.Fatalf("handoff %d %+v", code, action)
	}
	for range 2 {
		if payment, code := BarionWebhook(ctx, db, false, barionPaymentID); code != 200 || payment != nil {
			t.Fatalf("verification created an event payment %d", code)
		}
	}
	if n, err := db.Collection("payments").CountDocuments(ctx, bson.M{}); err != nil || n != 0 {
		t.Fatal("verification became revenue")
	}
	if _, code := HostedPayment(ctx, db, key, true); code != 404 {
		t.Fatal("replayed link")
	}
	page, code := SavedCards(ctx, db, "alice", false, 0, 6)
	if code != 200 || page["total"] != 1 || page["canAdd"] != true || releases != 1 {
		t.Fatalf("release count %d page %d %+v", releases, code, page)
	}
	card := page["items"].([]bson.M)[0]
	if card["last4"] != "0425" || card["providerPaymentMethodRef"] != nil {
		t.Fatal("mask failed")
	}
	req := dto.CheckoutRequest{SourceID: "event", TotalAmount: 12.34, Currency: "EUR", PaymentMethodID: text(card, "id")}
	user := bson.M{"userId": "alice"}
	next, failure := AuthorizeCheckout(ctx, db, user, false, req, "barion", "", "event_join")
	if failure != nil || next.Status != "requires_action" {
		t.Fatalf("challenge %+v %+v", next, failure)
	}
	key = hostedKey(t, next.PaymentURL)
	if info, code := HostedPayment(ctx, db, key, false); code != 200 || info.Challenge != "challenge" || info.Origin != origin {
		t.Fatalf("challenge %d %+v", code, info)
	}
	if _, code := HostedPayment(ctx, db, key, true); code != 204 {
		t.Fatalf("complete %d", code)
	}
	audit, err := PaymentAudit(ctx, db, "alice", "event", next.ID, false)
	if err != nil || audit["status"] != "captured" {
		t.Fatalf("final %+v %v", audit, err)
	}
	if _, code := HostedPayment(ctx, db, key, true); code != 404 || completions != 1 || starts != 2 {
		t.Fatal("repeat completion")
	}
}

func TestHostedRegistrationCancelChecksProviderOnce(t *testing.T) {
	db := operatorShop(t, "stripe")
	var cancelKey, id string
	expires := 0
	interceptCards(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/v1/checkout/sessions":
			id = r.FormValue("client_reference_id")
			u, err := url.Parse(r.FormValue("cancel_url"))
			if err != nil {
				t.Fatal(err)
			}
			cancelKey = u.Query().Get("cancel")
			return fmt.Sprintf(`{"id":"cs_setup","status":"open","url":"https://checkout.stripe.com/c/pay/cs_setup","expires_at":%d}`, time.Now().Add(time.Hour).Unix())
		case "/v1/checkout/sessions/cs_setup":
			return fmt.Sprintf(`{"id":"cs_setup","mode":"setup","client_reference_id":%q,"status":"open"}`, id)
		case "/v1/checkout/sessions/cs_setup/expire":
			expires++
			return `{"id":"cs_setup","status":"expired"}`
		}
		t.Fatal(r.URL.Path)
		return ""
	})
	ctx := t.Context()
	reg, failure := BeginRegistration(ctx, db, "alice", false, "stripe", "", "test")
	if failure != nil {
		t.Fatal(failure)
	}
	key := hostedKey(t, reg["paymentUrl"].(*string))
	if key == cancelKey || CancelHostedRegistration(ctx, db, cancelKey) != 404 {
		t.Fatal("cancel before consent")
	}
	if _, code := HostedPayment(ctx, db, key, true); code != 200 {
		t.Fatal(code)
	}
	if CancelHostedRegistration(ctx, db, key) != 404 || CancelHostedRegistration(ctx, db, cancelKey) != 200 || CancelHostedRegistration(ctx, db, cancelKey) != 404 || expires != 1 {
		t.Fatal("invalid cancel or replay")
	}
	row, code := CardRegistration(ctx, db, "alice", id, false, nil, false)
	if method, _ := row["paymentMethod"].(bson.M); code != 200 || row["status"] != "cancelled" || method != nil {
		t.Fatal(row)
	}
}

func TestBarionPollAndCallbackShareProviderWindow(t *testing.T) {
	db := operatorShop(t, "barion")
	ctx := t.Context()
	testdb.Insert(t, db, registrations, bson.M{"_id": "reg", "gatewayRegistrationId": barionPaymentID, "userId": "a", "provider": "barion", "status": "pending", "version": int64(0), "expiresAtIso": time.Now().Add(time.Hour).Format(time.RFC3339)})
	calls := 0
	interceptCards(t, func(r *http.Request) string {
		calls++
		return fmt.Sprintf(`{"PaymentId":%q,"PaymentRequestId":"myscoutee:reg","PaymentType":"DelayedCapture","Status":"Prepared","Currency":"EUR"}`, barionPaymentID)
	})
	for range 3 {
		if row, code := CardRegistration(ctx, db, "a", "reg", false, nil, false); code != 200 || row["status"] != "pending" {
			t.Fatalf("%v %d", row, code)
		}
	}
	if _, code := BarionWebhook(ctx, db, false, barionPaymentID); code != 429 || calls != 1 {
		t.Fatalf("duplicate read %d %d", code, calls)
	}
	if _, err := db.Collection(registrations).UpdateOne(ctx, bson.M{"_id": "reg"}, bson.M{"$set": bson.M{"nextGatewayReadAt": time.Now().Add(-time.Second)}}); err != nil {
		t.Fatal(err)
	}
	if _, code := BarionWebhook(ctx, db, false, barionPaymentID); code != 200 || calls != 2 {
		t.Fatalf("read did not resume %d %d", code, calls)
	}
}
