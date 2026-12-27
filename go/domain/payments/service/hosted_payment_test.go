package service

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	platform "github.com/fssrepository/myscoutee-base/server/go/domain/platform/service"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// Use the same operator configuration for the offline and integration suites.
func operatorConfigurationRow(t *testing.T, provider string) bson.M {
	t.Helper()
	t.Setenv("PAYMENT_ENABLE_PAY", "")
	t.Setenv("PAYMENT_BARION_SANDBOX", "")
	t.Setenv("PAYMENT_SIMULATOR_ENABLED", "true")
	file := filepath.Join(t.TempDir(), "master")
	if err := os.WriteFile(file, []byte(strings.Repeat("12", 32)), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPERATOR_CONFIGURATION_MASTER_KEY_PATH", file)
	envelope, err := (platform.DeploymentSecrets{}).Encrypt("payment-credential/"+provider, "operator-key")
	if err != nil {
		t.Fatal(err)
	}
	return bson.M{"_id": "deployment-configuration", "payment": bson.M{"providerId": provider, "credentialEnvelope": envelope, "merchantAccount": "merchant@example.org", "publicBaseUrl": "https://shop.example"}}
}

const offlineActionKey = "test-hosted-action-key-00000001"

func TestHostedRegistrationConsentAndProviderBinding(t *testing.T) {
	config := operatorConfigurationRow(t, "barion")
	operator := testdb.Rows("deploymentConfigurations", config)
	missing := testdb.Rows("deploymentConfigurations")
	const redirect = "https://secure.barion.com/Pay?id=1"
	registration := func(target string) bson.D {
		return testdb.Rows(registrations, bson.M{"userId": "alice", "provider": "barion", "gatewayRedirectUrl": target, "gatewayActionKey": offlineActionKey, "status": "pending", "expiresAtIso": time.Now().Add(time.Minute).Format(time.RFC3339), "verificationHold": bson.M{"amount": 1.0, "currency": "EUR"}})
	}
	success := bson.D{{Key: "ok", Value: 1}, {Key: "n", Value: 1}, {Key: "nModified", Value: 1}}
	conflict := bson.D{{Key: "ok", Value: 1}, {Key: "n", Value: 0}}
	failure := bson.D{{Key: "ok", Value: 0}, {Key: "errmsg", Value: "storage unavailable"}}
	for _, tc := range []struct {
		name         string
		confirm      bool
		replies      []bson.D
		status       int
		wantRedirect string
	}{
		{"preview", false, []bson.D{registration(redirect)}, 200, ""},
		{"missing redirect", true, []bson.D{registration("")}, 410, ""},
		{"confirmed", true, []bson.D{registration(redirect), operator, success}, 200, redirect},
		{"foreign redirect", true, []bson.D{registration("https://example.org/Pay"), operator}, 409, ""},
		{"wrong environment", true, []bson.D{registration("https://secure.test.barion.com/Pay"), operator}, 409, ""},
		{"operator disconnected", true, []bson.D{registration(redirect), missing}, 503, ""},
		{"registration changed", true, []bson.D{registration(redirect), operator, conflict}, 409, ""},
		{"write failed", true, []bson.D{registration(redirect), operator, failure}, 503, ""},
		{"read failed", true, []bson.D{failure}, 503, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.replies...).DB
			action, status := HostedPayment(t.Context(), db, offlineActionKey, tc.confirm)
			if status != tc.status || action.Redirect != tc.wantRedirect || action.Challenge != "" {
				t.Fatal(status, "unexpected hosted action")
			}
			if status == 200 && (action.Hold == nil || action.Hold.Amount != 1 || action.Hold.Currency != "EUR") {
				t.Fatal("missing verification notice")
			}
			if status != 200 && action != (HostedAction{}) {
				t.Fatal("returned a failed action")
			}
		})
	}
}

func TestHostedChallengeRequiresCurrentAuthorization(t *testing.T) {
	config := operatorConfigurationRow(t, "barion")
	noCard := testdb.Rows(registrations)
	noPayment := testdb.Rows("payments")
	operator := testdb.Rows("deploymentConfigurations", config)
	payment := func(age time.Duration) bson.D {
		return testdb.Rows("payments", bson.M{"provider": "barion", "userId": "alice", "gatewayChallenge": "proof", "gatewayAuthorizationId": barionPaymentID, "gatewayActionKey": offlineActionKey, "status": "customer_action_required", "createdDate": time.Now().Add(-age).Format(time.RFC3339)})
	}
	var requests []string
	interceptCards(t, func(r *http.Request) string {
		requests = append(requests, r.Method+" "+r.URL.Path)
		if r.Method == "POST" {
			var body struct{ PaymentID, POSKey string }
			if json.NewDecoder(r.Body).Decode(&body) != nil || body.PaymentID != barionPaymentID || body.POSKey != "operator-key" {
				t.Error("challenge was not bound to the operator and payment")
			}
			return `{"PaymentId":"ee849878c554ef118c0c001dd8b71cc5","IsSuccessful":true}`
		}
		return barionHosted
	})
	written := bson.D{{Key: "ok", Value: 1}, {Key: "n", Value: 1}, {Key: "nModified", Value: 1}}
	for _, tc := range []struct {
		name    string
		confirm bool
		replies []bson.D
		code    int
	}{
		{"issuer frame", false, []bson.D{noCard, payment(time.Second), operator}, 200},
		{"expired", false, []bson.D{noCard, payment(6 * time.Minute)}, 410},
		{"pending authorization missing", true, []bson.D{noCard, noPayment}, 404},
		{"already submitted", true, []bson.D{noCard, payment(time.Second), operator, noPayment}, 409},
		{"confirmed and rechecked", true, []bson.D{noCard, payment(time.Second), operator, payment(time.Second), written, operator, written}, 204},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requests = nil
			action, code := HostedPayment(t.Context(), testdb.Offline(t, tc.replies...).DB, offlineActionKey, tc.confirm)
			if code != tc.code {
				t.Fatal(code)
			}
			if code == 200 {
				if action != (HostedAction{Provider: "barion", Origin: "https://secure.barion.com", Challenge: "proof"}) {
					t.Fatal("incorrect issuer frame")
				}
			} else if action != (HostedAction{}) {
				t.Fatal("stale authorization exposed")
			}
			if code == 204 {
				if len(requests) != 2 || requests[0] != "POST /v2/Payment/Complete" || requests[1] != "GET /v4/payment/"+barionPaymentID+"/paymentstate" {
					t.Fatal("missing provider recheck after challenge", requests)
				}
			} else if len(requests) != 0 {
				t.Fatal("unexpected challenge submission")
			}
		})
	}
}

func TestHostedRegistrationRejectsUnexpectedProviderResponses(t *testing.T) {
	var reply string
	interceptCards(t, func(*http.Request) string { return reply })
	stripe := stripeProcessor{paymentGateway{provider: "stripe", endpoint: "https://api.stripe.com", publicURL: "https://shop.example"}}
	reply = `{"id":"cs_setup","status":"open","expires_at":4102444800,"url":"https://shop.example/checkout"}`
	if registration, code := stripe.startRegistration(t.Context(), registrationRequest{ID: "reg"}); code != 502 || registration.URL != "" {
		t.Fatal("accepted off-provider redirect", code)
	}
	barion := barionProcessor{paymentGateway{provider: "barion", endpoint: barionAPI, publicURL: "https://shop.example", merchant: "merchant@example.org"}}
	reply = strings.Replace(barionHosted, "ee849878c554ef118c0c001dd8b71cc5", "", 1)
	if registration, code := barion.startRegistration(t.Context(), registrationRequest{ID: "reg"}); code != 502 || registration.URL != "" {
		t.Fatal("offered a hold without a payment ID", code)
	}
	for _, reply = range []string{strings.Replace(barionHosted, "ee849878", "11111111", 1), strings.Replace(barionHosted, "{", `{"Errors":[{}],`, 1)} {
		if _, code := barion.barionState(t.Context(), barionPaymentID); code != 502 {
			t.Fatal("accepted unrelated or failed authorization", code)
		}
	}
}

func TestMerchantCredentialRotationAndSimulatorDisabled(t *testing.T) {
	row := operatorConfigurationRow(t, "stripe")
	t.Setenv("PAYMENT_SIMULATOR_ENABLED", "false")
	t.Setenv("PAYMENT_STRIPE_TEST_GATEWAY_ENABLED", "true")
	if endpoint, status := gatewayEndpoint("stripe", true); endpoint != "" || status != 503 {
		t.Fatal("demo payment was routed without the simulator")
	}
	t.Setenv("PAYMENT_STRIPE_API_KEY", "previous")
	missing := testdb.Rows("deploymentConfigurations")
	db := testdb.Offline(t, missing, missing, testdb.Rows("deploymentConfigurations", row)).DB
	if _, status := resolveGateway(t.Context(), db, false, "stripe", true); status != 503 {
		t.Fatal("new payment used previous credential")
	}
	gateway, status := resolveGateway(t.Context(), db, false, "stripe", false)
	if status != 200 || gateway.(stripeProcessor).credential != "previous" {
		t.Fatal("historical settlement lost previous credential")
	}
	t.Setenv("OPERATOR_CONFIGURATION_MASTER_KEY_PATH", filepath.Join(t.TempDir(), "missing"))
	if _, status := resolveGateway(t.Context(), db, false, "stripe", false); status != 503 {
		t.Fatal("invalid active credential allowed fallback")
	}
}
