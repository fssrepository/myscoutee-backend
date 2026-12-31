package service

import (
	"errors"
	"reflect"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func TestPaymentAuditOwnershipAndRevisions(t *testing.T) {
	ctx := t.Context()
	t.Setenv("PAYMENT_ENABLE_PAY", "true")
	anchor := bson.M{"userId": "u", "sourceId": "ev", "checkoutSessionId": "s"}
	for _, tc := range []struct {
		uid, source string
		steps       []bson.D
		fail        bool
	}{
		{"", "ev", nil, false}, {"u", "", nil, false}, {"u", "ev", []bson.D{testdb.Failure()}, true},
		{"other", "ev", []bson.D{payRows(anchor)}, false}, {"u", "other", []bson.D{payRows(anchor)}, false},
		{"u", "ev", []bson.D{payRows(anchor), testdb.Failure()}, true},
	} {
		got, err := PaymentAudit(ctx, testdb.Offline(t, tc.steps...).DB, tc.uid, tc.source, "s", false)
		if got != nil || (err != nil) != tc.fail {
			t.Fatal(got, err)
		}
	}
	latest := bson.M{"_id": "new", "revisionNumber": 2, "createdDate": "2026-03-01T10:00:00Z", "cancellationPolicy": bson.M{"enabled": true}, "basketItems": bson.A{nil, bson.M{"id": "a"}}}
	rows := payRows(bson.M{"revisionNumber": 1}, bson.M{"revisionNumber": 2}, bson.M{"revisionNumber": 2}, bson.M{"revisionNumber": 2, "createdDate": "2026-01-01T10:00:00Z"}, latest, bson.M{"revisionNumber": 2, "createdDate": "2026-02-01T10:00:00Z"})
	got, err := PaymentAudit(ctx, testdb.Offline(t, payRows(anchor), rows).DB, "u", "ev", "s", false)
	if err != nil || got["id"] != "new" || got["amount"] != 0.0 || got["basketItems"].([]dto.CheckoutBasketItem)[0].ID != "a" {
		t.Fatal(got, err)
	}
	delete(anchor, "checkoutSessionId")
	for _, tc := range []struct {
		state                                string
		challenge, auth, demo, enabled, fail bool
	}{
		{"customer_action_required", false, true, false, true, true}, {"authorization_pending", false, false, false, true, false},
		{"customer_action_required", true, true, false, true, false}, {"authorization_pending", false, true, true, true, false}, {"authorization_pending", false, true, false, false, false},
	} {
		if !tc.enabled {
			t.Setenv("PAYMENT_ENABLE_PAY", "false")
		}
		anchor["status"] = tc.state
		delete(anchor, "gatewayChallenge")
		delete(anchor, "gatewayAuthorizationId")
		if tc.challenge {
			anchor["gatewayChallenge"] = "action"
		}
		if tc.auth {
			anchor["gatewayAuthorizationId"] = "auth"
		}
		got, err := PaymentAudit(ctx, testdb.Offline(t, payRows(anchor)).DB, "u", "ev", "s", tc.demo)
		if (err != nil) != tc.fail || (got == nil) != tc.fail {
			t.Fatal(tc, got, err)
		}
	}
}

func TestPaymentAuditRejectsInvalidDocuments(t *testing.T) {
	for _, row := range []bson.M{
		{"cancellationPolicy": 1}, {"cancellationPolicy": bson.M{"enabled": "bad"}},
		{"basketItems": bson.A{bson.M{"quantity": "bad"}}}, {"pricingSummaryRows": bson.A{1}}, {"lineItems": bson.A{1}},
	} {
		row["userId"], row["sourceId"] = "u", "ev"
		if _, err := PaymentAudit(t.Context(), testdb.Offline(t, payRows(row)).DB, "u", "ev", "s", true); err == nil {
			t.Fatal(row)
		}
	}
}

func TestReusableAuthorizationSkipsMismatches(t *testing.T) {
	req := &dto.CheckoutRequest{TotalAmount: 10}
	rows := payRows(bson.M{"auditKind": "refund"}, bson.M{"paymentMethodId": "different"}, bson.M{"slotSourceId": "s"}, bson.M{"currency": "EUR"}, bson.M{"amount": 9.0},
		bson.M{"amount": 10.0}, bson.M{"amount": 10.0, "createdDate": "2026-02-01T10:00:00Z", "_id": "latest"}, bson.M{"amount": 10.0, "createdDate": "2026-01-01T10:00:00Z"})
	got, err := reusableAuthorization(t.Context(), testdb.Offline(t, rows).DB, req, "", "event_join")
	if err != nil || got["_id"] != "latest" {
		t.Fatal(err, got)
	}
	registry := bson.NewRegistry()
	registry.RegisterTypeDecoder(reflect.TypeFor[bson.M](), bson.ValueDecoderFunc(func(bson.DecodeContext, bson.ValueReader, reflect.Value) error {
		return errors.New("bad authorization")
	}))
	db := testdb.Offline(t, rows).DB.Client().Database("test", options.Database().SetRegistry(registry))
	if _, err := reusableAuthorization(t.Context(), db, req, "", ""); err == nil {
		t.Fatal("missing cursor decode error")
	}
}

func TestPaymentAffiliateAccounting(t *testing.T) {
	ctx := t.Context()
	w := testdb.Written(1)
	for _, tc := range []struct {
		name, state, provider, kind string
		amount, refund              float64
	}{
		{"booking", "captured", "stripe", "event_join", 10, 2}, {"purchase", "approved", "dummy", "client", 10, 0},
		{"offline", "approved", "cash", "event_join", 10, 0}, {"free", "captured", "stripe", "", 0, 0},
		{"release", "released", "stripe", "", 10, 0}, {"partial release", "released", "stripe", "", 10, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := bson.M{"_id": "p", "auditKind": "payment", "userId": "u", "status": tc.state, "provider": tc.provider, "amount": tc.amount, "currency": "EUR", "fulfillmentKind": tc.kind, "refundedAmount": tc.refund, "processedGatewayEventIds": bson.A{"operation:refund-request:p"}}
			if tc.refund > 0 {
				p["refundedAtIso"] = "now"
			}
			if tc.name == "booking" {
				p["euro"] = bson.M{"rate": "1"}
			}
			if tc.provider == "cash" {
				p["affiliateAttributionResolved"] = true
				p["affiliateOwnerUserId"] = "owner"
			}
			db := payHistoryDB(t)
			fallback := db.Respond
			db.Respond = func(cmd string, body bson.M) bson.D {
				switch body[cmd] {
				case "affiliateRegistrations":
					return payRows(bson.M{"referrerUserId": "owner"})
				case "affiliatePartners":
					if cmd == "find" {
						return payRows(bson.M{})
					}
				case "affiliatePaymentContributions":
					return payRows(bson.M{"version": int64(10)})
				}
				return fallback(cmd, body)
			}
			if code := savePayment(ctx, db.DB, nil, p, false); code != 200 || p["accountedSpentAmount"] != tc.amount || p["affiliateOwnerUserId"] != "owner" {
				t.Fatal(code, p)
			}
			marked := false
			for _, cmd := range db.Commands {
				if cmd.Lookup("updates", "0", "u", "$set", "affiliateRevenuePending").Type == bson.TypeBoolean {
					marked = true
				}
			}
			if !marked {
				t.Fatal("contribution not marked")
			}
		})
	}
	p := bson.M{"auditKind": "payment", "currency": "USD"}
	if code := savePayment(ctx, testdb.Offline(t, testdb.Failure()).DB, nil, p, false); code != 503 {
		t.Fatal(code)
	}
	if code := savePayment(ctx, testdb.Offline(t, payRows(bson.M{"referrerUserId": "owner"}), w, testdb.Failure()).DB, nil, p, false); code != 200 || p["affiliateRevenuePending"] != true {
		t.Fatal(code, p)
	}
	if projectPaymentDelta(ctx, nil, "u", "r", "?", 1) != 200 {
		t.Fatal("invalid currency")
	}
}

func TestPendingBookingFinalization(t *testing.T) {
	for _, tc := range []struct {
		row  bson.M
		fail bool
	}{{nil, false}, {bson.M{"bookingStatus": "joined"}, false}, {bson.M{"refundStatus": "partial"}, true}} {
		first := payRows()
		if tc.row != nil {
			tc.row["sourceId"] = "ev"
			first = payRows(tc.row)
		}
		db := testdb.Offline(t, first, testdb.Failure())
		if err := finalizePendingEventJoin(t.Context(), db.DB, bson.M{"userId": "u"}, "ev"); (err != nil) != tc.fail {
			t.Fatal(err)
		}
	}
	if profile, err := paymentProfile(t.Context(), testdb.Offline(t, payRows(bson.M{"workspaceGroupId": "ws"})).DB, nil); err != nil || profile["workspaceGroupId"] != "ws" {
		t.Fatal(profile, err)
	}
}
