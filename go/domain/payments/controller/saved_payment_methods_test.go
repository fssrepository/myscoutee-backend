package controller

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	auth "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/controller"
	account "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
	"github.com/fssrepository/myscoutee-backend/go/domain/payments/service"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestCardRoutesDoNotFallThroughToHistoryOrDeletion(t *testing.T) {
	mux := http.NewServeMux()
	RegisterMethods(mux, &auth.Auth{}, nil)
	for _, tc := range []struct{ method, url, want string }{
		{"GET", "registrations/reg", "registrations/{registrationId}"},
		{"DELETE", "registrations/reg", "registrations/{registrationId}"},
		{"POST", "registrations/callback", "registrations/callback"},
		{"GET", "hosted", "hosted"},
		{"POST", "hosted", "hosted"},
		{"GET", "pm/history", "{paymentMethodId}/{operation}"},
		{"DELETE", "pm", "{paymentMethodId}"},
	} {
		r := httptest.NewRequest(tc.method, "/payment-methods/"+tc.url, nil)
		_, matched := mux.Handler(r)
		if matched != tc.method+" /payment-methods/"+tc.want {
			t.Fatalf("%s %s routed to %q", tc.method, tc.url, matched)
		}
	}
}

func TestHostedNavigationUsesNonceAndEscapedDestination(t *testing.T) {
	for _, tc := range []struct{ target, script string }{
		{"https://checkout.stripe.com/path?token=</script><script>1", "location.replace("},
		{"", "document.forms[0].submit()"},
	} {
		w := httptest.NewRecorder()
		navigateHosted(w, tc.target)
		html := w.Body.String()
		_, suffix, found := strings.Cut(w.Header().Get("Content-Security-Policy"), "nonce-")
		nonce, _, _ := strings.Cut(suffix, "'")
		if !found || len(nonce) < 26 || !strings.Contains(html, `nonce="`+nonce+`"`) || !strings.Contains(html, tc.script) || strings.Contains(html, "</script><script>") {
			t.Fatal("invalid navigation page", html)
		}
	}
}

func TestChallengeLoadsOnlySelectedGateway(t *testing.T) {
	other := httptest.NewRecorder()
	renderChallenge(other, service.HostedAction{Provider: "stripe", Origin: "https://checkout.stripe.com", Challenge: "example"})
	if other.Code != http.StatusConflict || other.Body.Len() != 0 || other.Header().Get("Content-Security-Policy") != "" {
		t.Fatal("issuer frame accepted a different provider")
	}
	for _, origin := range []string{"https://secure.barion.com", "https://secure.test.barion.com", ""} {
		w := httptest.NewRecorder()
		renderChallenge(w, service.HostedAction{Provider: "barion", Origin: origin, Challenge: "example"})
		if origin == "" {
			if w.Code != http.StatusConflict || w.Body.Len() != 0 {
				t.Fatal("challenge without a gateway")
			}
			continue
		}
		html := w.Body.String()
		policy := w.Header().Get("Content-Security-Policy")
		if w.Code != 200 || strings.Count(html, origin+"/static/") != 2 || strings.Count(policy, origin) != 3 ||
			!strings.Contains(html, `gateway.authenticate("example")`) || strings.Contains(strings.ReplaceAll(html+policy, origin, ""), "barion.com") {
			t.Fatalf("unexpected challenge %s %s", html, policy)
		}
	}
}

func TestSimulatorRegistrationCallbackRejectsInvalidRequestsAndUsesStoredOwner(t *testing.T) {
	t.Setenv("PAYMENT_SIMULATOR_API_KEY", "sk_test_local")
	t.Setenv("PAYMENT_SIMULATOR_ENABLED", "true")
	const valid = "Bearer sk_test_local"
	const body = `{"registrationId":"reg","status":"completed","userId":"foreign"}`
	f := testdb.Offline(t, testdb.Rows("paymentMethodRegistrations", bson.M{"userId": "alice"}), testdb.Rows("paymentMethodRegistrations", bson.M{"_id": "reg", "userId": "alice", "status": "cancelled"}))
	mux := http.NewServeMux()
	RegisterMethods(mux, &auth.Auth{}, f.DB)
	for _, tc := range []struct {
		authorization, body string
		status              int
	}{
		{"", body, 401}, {"Bearer sk_test_other", body, 401}, {valid, "{", 400}, {valid, `{"registrationId":"reg","status":"pending"}`, 400}, {valid, body, 200},
	} {
		r := httptest.NewRequest("POST", "/payment-methods/registrations/callback", strings.NewReader(tc.body))
		r.Header.Set("Authorization", tc.authorization)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != tc.status || w.Body.Len() != 0 || tc.status != 200 && len(f.Commands) != 0 {
			t.Fatal(w.Code, len(f.Commands))
		}
	}
	if len(f.Commands) != 2 || f.Commands[1].Lookup("filter", "userId").StringValue() != "alice" {
		t.Fatal("owner not reloaded")
	}
}

func TestCardListAndStatusHTTPResponses(t *testing.T) {
	t.Setenv("PAYMENT_SIMULATOR_ENABLED", "false")
	const reg = "paymentMethodRegistrations"
	f := testdb.Offline(t, testdb.Failure(), testdb.Rows(reg), testdb.Rows("savedPaymentMethods", bson.M{"_id": "pm", "last4": "4242", "providerPaymentMethodRef": "private-token"}), testdb.Rows(reg), testdb.Rows(reg, bson.M{"_id": "reg", "status": "expired"}))
	a := account.Accounts{Sessions: account.Sessions{DB: f.DB, Demo: true}}
	for _, tc := range []struct {
		query    string
		status   int
		contains string
	}{
		{"?page=oops", 400, ""}, {"?size=2147483648", 400, ""}, {"?size=1", 503, ""}, {"", 200, `"last4":"4242"`},
	} {
		w := httptest.NewRecorder()
		listCards(w, httptest.NewRequest("GET", "/payment-methods"+tc.query, nil), a, nil, "alice")
		if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.contains) || strings.Contains(w.Body.String(), "private-token") {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	for _, code := range []int{404, 200} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/payment-methods/registrations/reg", nil)
		r.SetPathValue("registrationId", "reg")
		refreshRegistration(w, r, a, nil, "alice")
		if w.Code != code || code == 200 && !strings.Contains(w.Body.String(), `"status":"expired"`) {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	if len(f.Commands) != 5 {
		t.Fatal("invalid paging reached storage")
	}
}
