package service

import (
	"net/http"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestAuthorizationRejectsUnboundResults(t *testing.T) {
	ctx := t.Context()
	if simulator.CheckRedirect(nil, nil) != http.ErrUseLastResponse {
		t.Fatal("redirect allowed")
	}
	row := bson.M{"_id": "p", "provider": "stripe", "amount": 10.0, "currency": "EUR", "gatewayAuthorizationId": "auth", "checkoutSessionId": "s"}
	for _, tc := range []struct {
		name  string
		patch func(*authorizationResult)
	}{
		{"provider", func(r *authorizationResult) { r.Provider = "barion" }},
		{"currency", func(r *authorizationResult) { r.Currency = "USD" }},
		{"negative", func(r *authorizationResult) { r.Amount = -1 }},
		{"excess", func(r *authorizationResult) { r.Amount = 11 }},
		{"short", func(r *authorizationResult) { r.Amount = 9 }},
		{"authorization", func(r *authorizationResult) { r.AuthorizationID = "other" }},
		{"request", func(r *authorizationResult) { r.RequestID = "myscoutee:other" }},
		{"partial capture", func(r *authorizationResult) { r.Amount = 9; r.Status = "captured" }},
	} {
		result := authorizationResult{Provider: "stripe", Amount: 10, Currency: "eur", AuthorizationID: "auth", Status: "authorized"}
		tc.patch(&result)
		db := testdb.Offline(t, payRows(row))
		if _, code := applyGatewayAuthorization(ctx, db.DB, nil, "s", result, ""); code != 409 || len(db.Commands) != 1 {
			t.Error(tc.name, code)
		}
	}
	if got, code := gatewayPayment(ctx, testdb.Offline(t, payRows(), payRows(row)).DB, "p", authorizationResult{}); code != 200 || got["_id"] != "p" {
		t.Fatal(code, got)
	}
}

func TestGatewayReplayAndOptimisticLock(t *testing.T) {
	ctx := t.Context()
	for _, tc := range []struct {
		prior, next, event string
		duplicate          bool
	}{
		{"authorized", "authorized", "", true}, {"captured", "authorized", "", true}, {"captured", "failed", "", true},
		{"captured", "captured", "new", false}, {"failed", "authorized", "retry", false}, {"authorized", "customer_action_required", "event", true},
	} {
		row := bson.M{"provider": "stripe", "status": tc.prior, "gatewayAuthorizationId": "auth", "capturedAtIso": "original"}
		result := authorizationResult{Provider: "stripe", Status: tc.next, AuthorizationID: "auth"}
		db := payHistoryDB(t, payRows(row))
		got, status := applyGatewayAuthorization(ctx, db.DB, bson.M{}, "s", result, tc.event)
		if status != 200 || got.duplicate != tc.duplicate || got.payment["capturedAtIso"] != "original" || tc.duplicate && len(db.Commands) != 1 {
			t.Fatal(tc, status, got)
		}
	}
	row := payRows(bson.M{"_id": "p", "provider": "stripe", "gatewayAuthorizationId": "auth", "gatewayChallenge": "keep"})
	result := authorizationResult{Provider: "stripe", Status: "customer_action_required"}
	if _, code := applyGatewayAuthorization(ctx, testdb.Offline(t, row, testdb.Failure()).DB, nil, "s", result, ""); code != 503 {
		t.Fatal(code)
	}
	conflict := testdb.Written(0)
	db := testdb.Offline(t, row, conflict, row, conflict, row, conflict)
	if _, code := applyGatewayAuthorization(ctx, db.DB, bson.M{}, "s", result, ""); code != 409 || len(db.Commands) != 6 {
		t.Fatal(code)
	}
	db = testdb.Offline(t, row, conflict, row, testdb.Written(1))
	got, code := applyGatewayAuthorization(ctx, db.DB, bson.M{}, "s", result, "")
	if code != 200 || got.payment["gatewayChallenge"] != "keep" || got.payment["gatewayAuthorizationId"] != "auth" {
		t.Fatal(code, got)
	}
}

func TestAuthorizeCheckoutReuseAndFailures(t *testing.T) {
	t.Setenv("PAYMENT_ENABLE_PAY", "false")
	user := bson.M{"userId": "u"}
	req := dto.CheckoutRequest{SourceID: "ev", PaymentMethodID: "card"}
	none, fail, w := payRows(), testdb.Failure(), testdb.Written(1)
	prior := payRows(bson.M{"_id": "p", "paymentMethodId": "card", "checkoutSessionId": "s", "gatewaySessionId": "g", "status": "authorized"})
	card := payRows(bson.M{"status": "active", "expiryKey": 209912, "provider": "stripe"})
	event := payRows(bson.M{"creatorUserId": "host"})
	for _, tc := range []struct {
		name, start string
		steps       []bson.D
		want        int
	}{
		{"lookup", "g", []bson.D{none, fail}, 503}, {"basket", "s", []bson.D{none, prior, fail}, 503},
		{"gateway", "g", []bson.D{none, prior}, 200}, {"payment", "p", []bson.D{none, prior}, 200},
		{"no match", "x", []bson.D{none, prior}, 404}, {"not found", "x", []bson.D{none, none}, 404},
		{"disabled", "", []bson.D{none}, 503}, {"recipient", "", []bson.D{none, card, fail}, 503},
		{"demo insert", "", []bson.D{none, card, event, none, none, testdb.DuplicateKey()}, 409},
		{"demo basket", "", []bson.D{none, card, event, none, none, w, fail}, 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, failure := AuthorizeCheckout(t.Context(), payHistoryDB(t, tc.steps...).DB, user, tc.name != "disabled", req, "", tc.start, "event_join")
			if tc.want != 200 {
				if failure == nil || failure.Status != tc.want {
					t.Fatal(got, failure)
				}
			} else if failure != nil || got.ID != "s" || got.Status != "authorized" {
				t.Fatal(got, failure)
			}
		})
	}
}

func TestAuthorizeCheckoutProviderFailures(t *testing.T) {
	t.Setenv("PAYMENT_ENABLE_PAY", "true")
	interceptSimulator(t, func(*http.Request) string { return stripeDemoConfig })
	req := dto.CheckoutRequest{SourceID: "ev", PaymentMethodID: "card"}
	none, fail := payRows(), testdb.Failure()
	card := bson.M{"status": "active", "expiryKey": 209912, "provider": "stripe"}
	for _, tc := range []struct {
		name  string
		steps []bson.D
		want  int
	}{
		{"mismatch", []bson.D{none, payRows(bson.M{"status": "active", "expiryKey": 209912, "provider": "barion"})}, 409},
		{"query", []bson.D{none, payRows(card), fail}, 503}, {"reference", []bson.D{none, payRows(card), none, payRows(bson.M{"creatorUserId": "host"})}, 409},
	} {
		if _, failure := AuthorizeCheckout(t.Context(), testdb.Offline(t, tc.steps...).DB, bson.M{"userId": "u"}, true, req, "", "", "event_join"); failure == nil || failure.Status != tc.want {
			t.Fatal(tc.name, failure)
		}
	}
}

func TestAuthorizeCheckoutFailurePersistence(t *testing.T) {
	for _, tc := range []struct {
		name         string
		demo         bool
		want, writes int
	}{
		{"insert", false, 409, 0}, {"basket", false, 503, 1}, {"lost failure race", false, 409, 1},
		{"gateway", false, 502, 1}, {"live mismatch", false, 409, 0}, {"demo mismatch", true, 409, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := operatorConfigurationRow(t, "stripe")
			if tc.demo {
				t.Setenv("PAYMENT_STRIPE_TEST_GATEWAY_ENABLED", "true")
				t.Setenv("PAYMENT_STRIPE_API_BASE_URL", "http://payment-simulator:18082")
				t.Setenv("PAYMENT_SIMULATOR_APPLICATION_BASE_URL", "http://localhost/")
				interceptSimulator(t, func(*http.Request) string {
					return `{"provider":"stripe","connected":true,"credential":"sk_test_card"}`
				})
			}
			calls := 0
			interceptCards(t, func(*http.Request) string {
				calls++
				if tc.name == "gateway" {
					return "{}"
				}
				return `{"id":"pi_1","status":"requires_capture","currency":"eur","amount":1000}`
			})
			db := payHistoryDB(t)
			fallback := db.Respond
			writes := 0
			db.Respond = func(cmd string, body bson.M) bson.D {
				switch body[cmd] {
				case "deploymentConfigurations":
					return payRows(cfg)
				case "paymentProviders":
					return checkoutCatalog()
				case cards:
					return payRows(bson.M{"status": "active", "expiryKey": 209912, "provider": "stripe", "providerCustomerRef": "cus_1", "providerPaymentMethodRef": "pm_1"})
				case "events":
					if body["projection"].(bson.M)["organizerUserId"] != nil {
						return payRows(bson.M{"creatorUserId": "host"})
					}
				case "payments":
					switch cmd {
					case "find":
						if body["filter"].(bson.M)["checkoutSessionId"] != nil {
							return payRows(bson.M{"provider": "barion", "amount": 10.0, "currency": "EUR"})
						}
					case "insert":
						if tc.name == "insert" {
							return testdb.DuplicateKey()
						}
					case "update":
						writes++
						if tc.name == "lost failure race" {
							return testdb.Written(0)
						}
						if body["updates"].(bson.A)[0].(bson.M)["u"].(bson.M)["status"] != "failed" {
							t.Fatal("missing failure marker")
						}
					}
				case "eventCheckoutBasketItems":
					if cmd == "update" && (tc.name == "basket" || tc.name == "lost failure race") {
						return testdb.Failure()
					}
				}
				return fallback(cmd, body)
			}
			req := dto.CheckoutRequest{SourceID: "ev", PaymentMethodID: "card", TotalAmount: 10, Currency: "EUR"}
			got, failure := AuthorizeCheckout(t.Context(), db.DB, bson.M{"userId": "u"}, tc.demo, req, "stripe", "", "event_join")
			if got != nil || failure == nil || failure.Status != tc.want || writes != tc.writes || calls > 1 {
				t.Fatal(got, failure, writes, calls)
			}
		})
	}
}
