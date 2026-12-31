package controller

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/payments/service"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	auth "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/controller"
	account "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
	local "github.com/fssrepository/myscoutee-base/server/go/domain/localization/service"
	"github.com/fssrepository/myscoutee-base/server/go/domain/platform/config"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

type checkoutAuth struct {
	a      account.Accounts
	p      account.Principal
	labels map[string]string
}

func (a *checkoutAuth) Require(next auth.AuthHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { next(w, r, a.a, &a.p) }
}
func (a *checkoutAuth) Select(*http.Request) account.Accounts { return a.a }
func (a *checkoutAuth) RequestMessage(_ *mongo.Database, _ *http.Request, key string) *string {
	if v, ok := a.labels[key]; ok {
		return &v
	}
	return nil
}
func paymentRows(rows ...bson.M) bson.D { return testdb.Rows("payments", rows...) }
func checkoutFixture(t *testing.T, steps ...bson.D) (*checkoutAuth, *testdb.Mock) {
	t.Helper()
	t.Setenv("ADMIN_STATS_ENABLED", "false")
	t.Setenv("PAYMENT_ENABLE_PAY", "false")
	t.Setenv("PAYMENT_SIMULATOR_ENABLED", "false")
	db := testdb.Offline(t)
	db.Respond = func(cmd string, body bson.M) bson.D {
		if i := len(db.Commands) - 1; i < len(steps) {
			return steps[i]
		}
		switch cmd {
		case "find", "aggregate":
			return testdb.Rows(body[cmd].(string))
		case "update", "insert", "delete":
			return testdb.Written(1)
		case "findAndModify":
			return bson.D{{Key: "ok", Value: 1}, {Key: "value", Value: bson.M{}}}
		}
		t.Fatalf("unexpected command %s", cmd)
		return nil
	}
	a := &checkoutAuth{}
	a.a.DB = db.DB
	a.a.Config = &config.Runtime{}
	a.a.Demo = true
	a.p.UserID = "u"
	a.p.User = bson.M{"userId": "u"}
	return a, db
}
func checkResponse(t *testing.T, h http.Handler, method, path, body string, want int, fragment string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	h.ServeHTTP(w, r)
	if w.Code != want || !strings.Contains(w.Body.String(), fragment) {
		t.Fatalf("%s %s got %d %s", method, path, w.Code, w.Body.String())
	}
	return w
}

func TestCheckoutRoutes(t *testing.T) {
	fail, none := testdb.Failure(), paymentRows()
	query := "?userId=other&sourceId=ev"
	basket := "checkout/basket"
	audit := "checkout/payment-audit"
	promo := "checkout/promo-code/validate"
	input := `{"sourceId":"ev"}`
	ticket := paymentRows(bson.M{"sourceId": "ev", "label": "Ticket", "itemId": "t"})
	for _, tc := range []struct {
		name, method, path, body string
		steps                    []bson.D
		want                     int
		contains                 string
	}{
		{"no user", "GET", basket, "", nil, 400, ""}, {"no source", "GET", basket + "?userId=u", "", nil, 400, ""},
		{"anonymous", "GET", basket + query, "", nil, 401, ""}, {"read", "GET", basket + query, "", []bson.D{fail}, 503, ""},
		{"empty", "GET", basket + query, "", nil, 200, ""}, {"loaded", "GET", basket + query, "", []bson.D{ticket}, 200, "Ticket"},
		{"bad basket", "POST", basket, "{", nil, 400, ""}, {"save", "POST", basket, input, nil, 200, ""}, {"write", "POST", basket, input, []bson.D{fail}, 503, ""},
		{"bad state", "POST", "checkout/state", "{", nil, 400, ""}, {"anonymous state", "POST", "checkout/state", input, nil, 401, ""}, {"state", "POST", "checkout/state", input, nil, 200, ""},
		{"bad promo", "POST", promo, "{", nil, 400, ""}, {"promo missing", "POST", promo, "{}", nil, 400, ""},
		{"fallback", "POST", promo, input, []bson.D{paymentRows(bson.M{})}, 200, "not valid"},
		{"translation", "POST", promo, input, []bson.D{paymentRows(bson.M{})}, 200, "invalid promo"},
		{"valid", "POST", promo, `{"sourceId":"ev","code":"early"}`, []bson.D{paymentRows(bson.M{"pricing": bson.M{"audience": bson.M{"enabled": true, "promoCodes": bson.A{bson.M{"code": "EARLY"}}}}})}, 200, `"valid":true`},
		{"bad checkout", "POST", "checkout", "{", nil, 400, ""}, {"missing event", "POST", "checkout", "{}", nil, 400, ""}, {"checkout", "POST", "checkout", input, nil, 200, "approved"},
		{"audit user", "GET", audit, "", nil, 400, ""}, {"audit source", "GET", audit + "?userId=u", "", nil, 400, ""}, {"audit session", "GET", audit + query, "", nil, 400, ""},
		{"audit unavailable", "GET", audit + query + "&paymentSessionId=s", "", []bson.D{fail}, 503, ""}, {"audit empty", "GET", audit + query + "&paymentSessionId=s", "", nil, 200, ""},
		{"audit", "GET", audit + query + "&paymentSessionId=s", "", []bson.D{paymentRows(bson.M{"userId": "u", "sourceId": "ev", "_id": "p"})}, 200, `"id":"p"`},
		{"pay session", "POST", "pay", "", nil, 400, ""}, {"bad pay", "POST", "pay?paymentSessionId=s", "{", nil, 400, ""},
		{"failed pay", "POST", "pay?paymentSessionId=s", input, []bson.D{fail}, 503, ""}, {"pay", "POST", "pay?paymentSessionId=", input, nil, 200, "approved"},
		{"bad authorization", "POST", "checkout/authorize", "{", nil, 400, ""}, {"card missing", "POST", "checkout/authorize", input, nil, 400, ""},
		{"authorization", "POST", "checkout/authorize", `{"sourceId":"ev","paymentMethodId":"card"}`, []bson.D{none, paymentRows(bson.M{"status": "active", "expiryKey": 209912})}, 200, "approved"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, db := checkoutFixture(t, tc.steps...)
			if strings.HasPrefix(tc.name, "anonymous") {
				a.p.User = nil
			}
			labels := local.Consumer(nil)
			if tc.name == "translation" {
				labels = local.Consumer(func(context.Context, string, string, string) (local.Bundle, error) {
					return local.Bundle{Lang: "en", Data: map[string]string{service.InvalidPromoKey: "invalid promo"}}, nil
				})
			}
			mux := http.NewServeMux()
			Register(mux, a, map[*mongo.Database]*local.Cache{db.DB: labels})
			checkResponse(t, mux, tc.method, "/activities/events/"+tc.path, tc.body, tc.want, tc.contains)
			if tc.name == "loaded" && db.Commands[0].Lookup("filter", "userId").StringValue() != "u" {
				t.Fatal("used untrusted query identity")
			}
		})
	}
}

func TestPaymentSimulatorAdminScope(t *testing.T) {
	for _, tc := range []struct {
		name string
		want int
	}{{"live", 403}, {"member", 403}, {"missing", 403}, {"other", 403}, {"lookup", 503}, {"service", 502}, {"success", 200}} {
		t.Run(tc.name, func(t *testing.T) {
			a, db := checkoutFixture(t)
			a.a.Demo = tc.name != "live"
			a.p.Admin = tc.name != "member"
			a.p.UserID = "admin-demo-ava"
			if tc.name == "missing" {
				a.p.UserID = ""
			}
			if tc.name == "other" {
				a.p.User["accountUserId"] = "other"
			}
			if tc.name == "lookup" {
				db.Respond = func(string, bson.M) bson.D { return testdb.Failure() }
			}
			mux := http.NewServeMux()
			called := false
			registerSimulator(mux, a, func(_ context.Context, _ *mongo.Database, group *string, authorization bool) (service.GatewayConfigurationAccess, int) {
				called = true
				if !authorization || group != nil {
					t.Fatal(group, authorization)
				}
				return service.GatewayConfigurationAccess{}, tc.want
			})
			checkResponse(t, mux, "POST", "/admin/payment-simulator/authorization-access", "", tc.want, "")
			if called != (tc.name == "service" || tc.name == "success") {
				t.Fatal(called)
			}
		})
	}
}
