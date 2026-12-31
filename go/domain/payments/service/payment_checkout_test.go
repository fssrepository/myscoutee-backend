package service

import (
	"net/http"
	"strings"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func checkoutCatalog() bson.D {
	return payRows(bson.M{"_id": "stripe", "label": "Stripe"}, bson.M{"_id": "barion", "label": "Barion"})
}
func checkoutProvider(id string) bson.D { return payRows(bson.M{"payment": bson.M{"providerId": id}}) }

func TestCheckoutProviderResolution(t *testing.T) {
	if gatewayHTTP.CheckRedirect(nil, nil) != http.ErrUseLastResponse {
		t.Fatal("redirect allowed")
	}
	t.Setenv("PAYMENT_SIMULATOR_ENABLED", "false")
	t.Setenv("PAYMENT_ENABLE_PAY", "")
	none, fail := checkoutProvider(""), testdb.Failure()
	for _, tc := range []struct {
		requested string
		steps     []bson.D
		want      int
	}{
		{"", []bson.D{fail}, 503}, {"", []bson.D{none}, 503}, {"stripe", []bson.D{none}, 400},
		{"", []bson.D{checkoutProvider("barion"), fail}, 503}, {"", []bson.D{checkoutProvider("other"), checkoutCatalog()}, 503},
		{"", []bson.D{checkoutProvider("barion"), checkoutCatalog()}, 200},
	} {
		got, failure := resolvePaymentProvider(t.Context(), testdb.Offline(t, tc.steps...).DB, true, tc.requested)
		if tc.want == 200 && (got != "barion" || failure != nil) || tc.want != 200 && (failure == nil || failure.Status != tc.want) {
			t.Fatal(got, failure)
		}
	}
	if _, enabled, failure := configuredProvider(t.Context(), nil, true, ""); enabled || failure != nil {
		t.Fatal(enabled, failure)
	}
	interceptSimulator(t, func(*http.Request) string { return stripeDemoConfig })
	if got, enabled, failure := configuredProvider(t.Context(), nil, true, ""); !enabled || failure != nil || got != "stripe" {
		t.Fatal(got, enabled, failure)
	}
}

func TestCheckoutRecipient(t *testing.T) {
	none, fail := payRows(), testdb.Failure()
	if _, err := paymentRecipient(t.Context(), testdb.Offline(t, none, fail).DB, "asset:1"); err == nil {
		t.Fatal("missing asset error")
	}
	db := testdb.Offline(t, payRows(bson.M{}), payRows(bson.M{}), payRows(bson.M{"ownerUserId": "owner"}))
	if got, err := paymentRecipient(t.Context(), db.DB, "asset:1"); got != "owner" || err != nil || db.Commands[2].Lookup("filter", "assetId").StringValue() != "1" {
		t.Fatal(got, err)
	}
}

func TestCheckoutPersistsBeforeBasket(t *testing.T) {
	t.Setenv("PAYMENT_ENABLE_PAY", "false")
	none, fail, w := payRows(), testdb.Failure(), testdb.Written(1)
	recipient := payRows(bson.M{"creatorUserId": "host"})
	req := dto.CheckoutRequest{SourceID: "ev", BasketItems: []*dto.CheckoutBasketItem{nil, {Kind: "resource", ID: "r"}}}
	user := bson.M{"userId": "u"}
	for _, tc := range []struct {
		name  string
		steps []bson.D
		demo  bool
		want  int
	}{
		{"reprice", []bson.D{fail}, true, 503}, {"disabled", []bson.D{none}, false, 503}, {"recipient", []bson.D{none, fail}, true, 503},
		{"payment", []bson.D{none, recipient, none, none, testdb.DuplicateKey()}, true, 409}, {"basket", []bson.D{none, recipient, none, none, w, fail}, true, 503},
		{"demo", []bson.D{none, recipient}, true, 200}, {"gateway", []bson.D{none, checkoutProvider("stripe"), checkoutCatalog(), recipient}, false, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "gateway" {
				t.Setenv("PAYMENT_ENABLE_PAY", "true")
			}
			db := payHistoryDB(t, tc.steps...)
			got, failure := Checkout(t.Context(), db.DB, user, tc.demo, req, "")
			if tc.want != 200 {
				if failure == nil || failure.Status != tc.want {
					t.Fatal(got, failure)
				}
			} else if failure != nil || got == nil || tc.demo && !strings.HasPrefix(got.ID, "dummy_") || !tc.demo && (got.Status != "pending" || got.Mode != "gateway") {
				t.Fatal(got, failure)
			}
		})
	}
}

func TestPayReconcilesSession(t *testing.T) {
	t.Setenv("PAYMENT_ENABLE_PAY", "false")
	req := dto.CheckoutRequest{SourceID: "ev"}
	if !compatiblePayment(bson.M{"userId": "u"}, &req) {
		t.Fatal("missing optional user")
	}
	user := bson.M{"userId": "u"}
	none, fail, w := payRows(), testdb.Failure(), testdb.Written(1)
	event := payRows(bson.M{"creatorUserId": "host"})
	existing := payRows(bson.M{"_id": "p", "userId": "u", "bookingStatus": "joined", "refundStatus": "", "euro": bson.M{}, "affiliateAttributionResolved": true})
	for _, tc := range []struct {
		name, id string
		steps    []bson.D
		want     int
	}{
		{"disabled", "", nil, 503}, {"lookup", "s", []bson.D{fail}, 503}, {"reprice", "", []bson.D{fail}, 503}, {"conflict", "s", []bson.D{payRows(bson.M{"userId": "x"}), none}, 409},
		{"recipient", "", []bson.D{none, fail}, 503}, {"save", "s", []bson.D{existing, none, event, testdb.Written(0)}, 409},
		{"basket", "s", []bson.D{existing, none, event, w, fail}, 503},
		{"existing", "s", []bson.D{existing, none, event}, 200}, {"started", "s", []bson.D{payRows(bson.M{"checkoutSessionId": "s"}), none, event}, 200},
		{"new", "", []bson.D{none, event}, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := payHistoryDB(t, tc.steps...)
			got, failure := Pay(t.Context(), db.DB, user, tc.name != "disabled", req, tc.id, "")
			if tc.want != 200 {
				if failure == nil || failure.Status != tc.want {
					t.Fatal(got, failure)
				}
			} else if failure != nil || got.Status != "approved" || got.ID == "" || tc.id != "" && got.ID != tc.id {
				t.Fatal(got, failure)
			}
			if tc.name == "existing" {
				saved := db.Commands[3].Lookup("updates", "0", "u").Document()
				if saved.Lookup("bookingStatus").StringValue() != "joined" || saved.Lookup("refundStatus").StringValue() != "none" || saved.Lookup("checkoutSessionId").StringValue() != "s" {
					t.Fatal(saved)
				}
			}
		})
	}
}

func TestPaymentGatewayCheckout(t *testing.T) {
	if checkoutSessionStatus("authorization_pending") != "pending" || checkoutSessionStatus("authorized") != "authorized" {
		t.Fatal("checkout state")
	}
	operator := payRows(operatorConfigurationRow(t, "stripe"))
	interceptCards(t, func(r *http.Request) string {
		if r.FormValue("client_reference_id") != "s" {
			t.Fatal("session")
		}
		return `{"id":"cs_1","url":"https://shop.example/redirect","status":"open"}`
	})
	user := bson.M{"userId": "u"}
	req := dto.CheckoutRequest{SourceID: "ev"}
	none := payRows()
	for _, tc := range []struct {
		id    string
		reply bson.D
		want  int
	}{{"", nil, 400}, {"s", testdb.Failure(), 503}, {"s", operator, 200}} {
		steps := []bson.D{checkoutProvider("stripe"), checkoutCatalog()}
		if tc.id != "" {
			steps = append(steps, payRows(bson.M{"_id": "p"}))
		}
		db := payHistoryDB(t, append(steps, none, payRows(bson.M{"creatorUserId": "host"}), tc.reply)...)
		got, failure := Pay(t.Context(), db.DB, user, false, req, tc.id, "stripe")
		if tc.want != 200 {
			if failure == nil || failure.Status != tc.want {
				t.Fatal(tc.want, got, failure)
			}
		} else if failure != nil || got.Status != "requires_action" || got.ID != "cs_1" || got.PaymentURL == nil {
			t.Fatal(got, failure)
		}
	}
}
