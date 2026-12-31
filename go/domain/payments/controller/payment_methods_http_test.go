package controller

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/payments/service"
	account "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func TestPaymentMethodEndpoints(t *testing.T) {
	receipt := paymentRows(bson.M{"_id": "p", "userId": "payer", "recipientUserId": "u", "provider": "cash", "receiptNote": "", "amount": 10.0, "currency": "EUR", "fulfillmentKind": "cash-receipt"})
	participants := paymentRows(bson.M{"userId": "payer"}, bson.M{"userId": "u"})
	blocked := paymentRows(bson.M{"userId": "payer", "blockedUserIds": bson.A{"u"}})
	approved := paymentRows(bson.M{"_id": "refund:p", "refundRequestStatus": "approved", "amount": 2.0})
	p := paymentRows(bson.M{"_id": "p", "userId": "u", "recipientUserId": "r", "amount": 10.0, "status": "captured"})
	for _, tc := range []struct {
		name, method, path, body string
		steps                    []bson.D
		want                     int
	}{
		{"anonymous", "GET", "", "", nil, 401}, {"operation", "GET", "/m/invalid", "", nil, 404},
		{"card", "GET", "/m/history", "", nil, 404}, {"history", "GET", "/history", "", []bson.D{paymentRows(bson.M{"count": bson.A{}, "page": bson.A{}})}, 200}, {"page", "GET", "/history?size=x", "", nil, 400},
		{"currency json", "POST", "/summary-currency", "{", nil, 400}, {"currency", "POST", "/summary-currency", `{"currency":"EUR"}`, nil, 200}, {"invalid", "POST", "/summary-currency", "{}", nil, 400},
		{"registration json", "POST", "/registrations", "{", nil, 400}, {"registration", "POST", "/registrations", "{}", nil, 503}, {"delete", "DELETE", "/m", "", nil, 404},
		{"request absent", "POST", "/history/p/refund-request", "", nil, 404}, {"request", "POST", "/history/p/refund-request", "", []bson.D{p, approved}, 200},
		{"approve absent", "POST", "/history/p/refund-approve", "", nil, 404}, {"approve", "POST", "/history/p/refund-approve", "", []bson.D{receipt, receipt, approved}, 200},
		{"cash json", "POST", "/history/cash", "{", nil, 400}, {"cash invalid", "POST", "/history/cash", "{}", nil, 400},
		{"cash", "POST", "/history/cash", `{"payerUserId":"payer","currency":"EUR","amount":10,"requestId":"aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"}`, []bson.D{participants, receipt, blocked}, 200},
		{"missing receipt", "DELETE", "/history/cash/p", "", nil, 404}, {"delete receipt", "DELETE", "/history/cash/p", "", []bson.D{receipt}, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, db := checkoutFixture(t, tc.steps...)
			if tc.name == "anonymous" {
				a.p.User = nil
			}
			mux := http.NewServeMux()
			RegisterMethods(mux, a, db.DB)
			checkResponse(t, mux, tc.method, "/payment-methods"+tc.path, tc.body, tc.want, "")
		})
	}
}

func TestRegistrationTitleAndFailure(t *testing.T) {
	for _, title := range []string{"", "Register"} {
		a, _ := checkoutFixture(t)
		a.a.Demo = false
		if title != "" {
			a.labels = map[string]string{"payment.registration.title": title}
		}
		begin := beginRegistration(a, func(_ context.Context, _ *mongo.Database, uid string, demo bool, provider, replaces, got string) (bson.M, *service.PaymentError) {
			if uid != "u" || demo || provider != "stripe" || replaces != "m" || got != title {
				t.Fatal(uid, demo, provider, replaces, got)
			}
			if title == "" {
				return nil, &service.PaymentError{Status: 409, Code: "PAYMENT_PROVIDER_CHANGED"}
			}
			return bson.M{"id": "reg"}, nil
		})
		h := a.Require(func(w http.ResponseWriter, r *http.Request, ac account.Accounts, p *account.Principal) {
			begin(w, r, ac, p, "u")
		})
		status, fragment := 200, "reg"
		if title == "" {
			status, fragment = 409, "PAYMENT_PROVIDER_CHANGED"
		}
		checkResponse(t, h, "POST", "/", `{"provider":"stripe","replacesPaymentMethodId":"m"}`, status, fragment)
	}
}

func TestHostedRegistrationHTTP(t *testing.T) {
	const key = "registration-test-key-00000001"
	row := paymentRows(bson.M{"_id": "r", "userId": "u", "gatewayRedirectUrl": "https://shop.example/", "expiresAtIso": "2099-01-01T10:00:00Z"})
	cancelled := paymentRows(bson.M{"_id": "r", "userId": "u", "status": "cancelled"})
	for _, tc := range []struct {
		name, method, key string
		steps             []bson.D
		want              int
		contains          string
	}{
		{"demo", "GET", "key=" + key, nil, 404, ""}, {"unknown", "GET", "key=short", nil, 404, ""},
		{"form", "GET", "cancel=" + key, nil, 200, "submit()"}, {"invalid cancel", "POST", "cancel=short", nil, 404, ""},
		{"cancel", "POST", "cancel=" + key, []bson.D{row, cancelled}, 303, ""},
		{"no consent", "GET", "key=" + key, []bson.D{row}, 503, ""}, {"no proceed", "GET", "key=" + key, []bson.D{row}, 503, ""},
		{"consent", "GET", "key=" + key, []bson.D{row}, 200, "Continue"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := checkoutFixture(t, tc.steps...)
			t.Setenv("PAYMENT_ENABLE_PAY", "true")
			a.a.Demo = tc.name == "demo"
			if tc.name != "no consent" {
				a.labels = map[string]string{"payment.registration.consent": "Consent"}
			}
			if tc.name == "consent" {
				a.labels["payment.registration.continue"] = "Continue"
			}
			w := checkResponse(t, hostedPayment(a), tc.method, "/payment-methods/hosted?"+tc.key, "", tc.want, tc.contains)
			if w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Referrer-Policy") != "no-referrer" {
				t.Fatal(w.Header())
			}
			if tc.want == 303 && w.Header().Get("Location") != "/game?payment=cancel" {
				t.Fatal(w.Header())
			}
		})
	}
	for _, method := range []string{"GET", "POST"} {
		w := httptest.NewRecorder()
		renderHostedPayment(w, httptest.NewRequest(method, "/", nil), nil, nil, service.HostedAction{Provider: "barion", Origin: "https://secure.barion.com", Challenge: "data", Redirect: "https://shop.example/"})
		if w.Code != 200 || w.Header().Get("Content-Security-Policy") == "" {
			t.Fatal(method, w.Code)
		}
	}
}
