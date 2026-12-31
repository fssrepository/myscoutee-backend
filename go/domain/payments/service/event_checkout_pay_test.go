package service

import (
	"github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
	repo "github.com/fssrepository/myscoutee-backend/go/domain/payments/repository"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"testing"
)

func TestPendingEventJoinUsesMostRecentPayment(t *testing.T) {
	ctx := t.Context()
	ids := []string{"a", "b"}
	if got, err := PendingEventJoinIDs(ctx, nil, "", ids); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
	if got, err := PendingEventJoinIDs(ctx, nil, "u", nil); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
	if _, err := PendingEventJoinIDs(ctx, testdb.Offline(t, testdb.Failure()).DB, "u", ids); err == nil {
		t.Fatal("missing query error")
	}
	db := testdb.Offline(t, payRows(bson.M{"sourceId": "a", "createdDate": "2025-01-01T10:00:00Z"}, bson.M{"sourceId": "a", "bookingStatus": "joined", "joinedAtIso": "2025-01-02T10:00:00Z"}, bson.M{"sourceId": "a"}, bson.M{"sourceId": "b"}))
	if got, err := PendingEventJoinIDs(ctx, db.DB, "u", ids); err != nil || len(got) != 1 || !got["b"] {
		t.Fatal(got, err)
	}
}

func TestPayEventCheckoutBeforeAuthorization(t *testing.T) {
	ctx := t.Context()
	user := bson.M{"userId": "u"}
	if _, fail := PayEventCheckout(ctx, nil, true, nil, nil, EventPaymentRequest{SourceID: "ev"}, ""); fail == nil || fail.Status != 400 {
		t.Fatal(fail)
	}
	if _, fail := PayEventCheckout(ctx, nil, true, user, nil, EventPaymentRequest{}, ""); fail == nil || fail.Status != 400 {
		t.Fatal(fail)
	}
	for _, tc := range []struct {
		name, fail string
		code       int
	}{
		{"empty", "", 200}, {"save", "insert " + repo.BasketItems, 503}, {"load", "find " + repo.BasketItems, 503},
		{"snapshot", "find events", 503}, {"record", "join", 503}, {"workspace", "", 403}, {"foreign slot", "", 403}, {"matching slot", "", 400},
		{"full lookup", "find payments", 503}, {"full update", "update " + repo.BasketItems, 503}, {"full", "", 200}, {"full joined", "", 400},
		{"missing parent", "", 404}, {"parent query", "", 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PAYMENT_ENABLE_PAY", "false")
			f := newJoinFixture()
			f.fail = tc.fail
			f.basket = bson.M{"sourceId": "ev", "label": "Ticket", "itemId": "t", "slotSourceId": "  "}
			req := EventPaymentRequest{SourceID: "ev"}
			switch tc.name {
			case "empty":
				f.basket = nil
			case "save", "record":
				req.Checkout = &dto.CheckoutRequest{BasketItems: []*dto.CheckoutBasketItem{{Kind: "event"}}}
			case "workspace":
				f.event["workspaceGroupId"] = "other"
			case "foreign slot", "matching slot":
				f.basket["slotSourceId"] = " s "
				f.event["sourceId"] = "s"
				f.event["parentEventId"] = "ev"
				if tc.name == "foreign slot" {
					f.event["parentEventId"] = "other"
				}
			case "full", "full update", "full lookup", "full joined":
				f.event["full"] = true
				if tc.name == "full joined" {
					f.payment["bookingStatus"] = "joined"
				}
			case "missing parent", "parent query":
				f.event = nil
			}
			db := f.database(t)
			if tc.name == "parent query" {
				fallback := db.Respond
				n := 0
				db.Respond = func(cmd string, body bson.M) bson.D {
					if body["find"] == "events" && body["projection"].(bson.M)["full"] != nil {
						n++
						if n == 2 {
							return testdb.Failure()
						}
					}
					return fallback(cmd, body)
				}
			}
			got, failure := PayEventCheckout(ctx, db.DB, true, user, nil, req, "")
			if tc.code != 200 {
				if failure == nil || failure.Status != tc.code {
					t.Fatal(failure, got)
				}
			} else if failure != nil || tc.name == "empty" && got != nil || tc.name == "full" && (got == nil || got.Result["pendingReason"] != "waitlist") {
				t.Fatal(got, failure)
			}
		})
	}
}

func TestPayEventCheckoutAfterAuthorization(t *testing.T) {
	for _, tc := range []struct {
		name, fail, membership, reason string
		code                           int
	}{
		{"accepted", "", "accepted", "", 200}, {"pending", "", "payment_pending", "", 200},
		{"pending update", "second basket update", "", "", 503}, {"accepted update", "second basket update", "", "", 503},
		{"join error", "find accessPolicyDefinitions", "", "", 503}, {"join denied", "", "", "", 403}, {"failed update", "second basket update", "", "", 503},
		{"approval", "", "pending", "approval", 200}, {"waitlist", "", "pending", "waitlist", 200}, {"dummy", "", "accepted", "", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newJoinFixture()
			f.fail = tc.fail
			f.basket = bson.M{"sourceId": "ev", "itemId": "ticket", "label": "Entry"}
			req := EventPaymentRequest{SourceID: "ev", CheckoutSessionID: "s"}
			switch tc.name {
			case "pending", "pending update":
				f.payment["status"] = "customer_action_required"
			case "join denied", "failed update":
				f.member = nil
			case "join error":
				f.member = nil
			case "approval", "waitlist":
				f.member["status"] = "pending"
				f.event["approvalRequired"] = true
				if tc.name == "waitlist" {
					f.event["full"] = true
					f.payment["bookingStatus"] = "joined"
				}
			case "dummy":
				t.Setenv("PAYMENT_ENABLE_PAY", "false")
				req.CheckoutSessionID = ""
				req.Checkout = &dto.CheckoutRequest{PaymentMethodID: "card"}
			}
			db := f.database(t)
			if tc.name == "join denied" || tc.name == "failed update" {
				fallback := db.Respond
				db.Respond = func(cmd string, body bson.M) bson.D {
					if body["find"] == "accessPolicyDefinitions" {
						return payRows()
					}
					return fallback(cmd, body)
				}
			}
			if tc.name == "dummy" {
				fallback := db.Respond
				db.Respond = func(cmd string, body bson.M) bson.D {
					if body["find"] == cards {
						return payRows(bson.M{"status": "active", "expiryKey": 209912})
					}
					return fallback(cmd, body)
				}
			}
			got, failure := PayEventCheckout(t.Context(), db.DB, true, bson.M{"userId": "u"}, &refundOutbox{}, req, "")
			if tc.code != 200 {
				if failure == nil || failure.Status != tc.code {
					t.Fatal(failure, got)
				}
			} else if failure != nil || got == nil || got.Result["membershipStatus"] != tc.membership || text(got.Result, "pendingReason") != tc.reason {
				t.Fatal(failure, got)
			}
		})
	}
}
