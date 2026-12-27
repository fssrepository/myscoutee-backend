package service

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestRefundCancellationReleasesHoldWithoutCapturedRefund(t *testing.T) {
	operator := testdb.Rows("deploymentConfigurations", operatorConfigurationRow(t, "stripe"))
	for _, tc := range []struct {
		name, operation, state string
		refund                 float64
		want                   int
	}{
		{"release hold", "cancel", "canceled", 32, 200},
		{"retain unpaid difference", "capture", "succeeded", 12, 200},
		{"unexpected release response", "cancel", "requires_capture", 32, 502},
		{"malformed capture response", "capture", "invalid", 12, 502},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := refundIntent()
			row["status"], row["bookingStatus"] = "authorized", "joined"
			row["euro"] = bson.M{}
			for _, key := range []string{"gatewayRefundStatus", "gatewayRefundOperationKey", "gatewayRefundAmount", "gatewayRefundTargetAmount", "lastGatewayError"} {
				delete(row, key)
			}
			calls := 0
			interceptCards(t, func(r *http.Request) string {
				calls++
				if calls == 1 {
					if r.Method != "GET" || r.URL.Path != "/v1/payment_intents/pi_1" {
						t.Errorf("authorization lookup: %s %s", r.Method, r.URL.Path)
					}
					return `{"id":"pi_1","status":"requires_capture","currency":"eur","amount":3200}`
				}
				if r.Method != "POST" || r.URL.Path != "/v1/payment_intents/pi_1/"+tc.operation {
					t.Fatalf("unexpected gateway call %s %s", r.Method, r.URL.Path)
				}
				if tc.operation == "cancel" {
					if r.Header.Get("Idempotency-Key") != "cancel-booking:payment-1" || r.FormValue("cancellation_reason") != "requested_by_customer" {
						t.Errorf("cancel: %v", r.Form)
					}
				} else if r.Header.Get("Idempotency-Key") != "refund-request:payment-1" || r.FormValue("amount_to_capture") != "2000" {
					t.Errorf("partial capture: %v", r.Form)
				}
				if tc.state == "invalid" {
					return "{"
				}
				return fmt.Sprintf(`{"id":"pi_1","status":%q,"currency":"eur","amount":3200}`, tc.state)
			})
			db := testdb.Offline(t, operator, testdb.Rows("payments", row), testdb.Written(1), testdb.Written(1), testdb.Written(1), testdb.Written(1))
			user := bson.M{"userId": "nova"}
			if tc.operation == "capture" {
				got, code := settleAuthorization(t.Context(), db.DB, user, row, false, tc.refund, "refund-request")
				if code != tc.want || calls != 2 || code == 200 && got["status"] != "captured" {
					t.Fatalf("capture: status %d, calls %d, payment %v", code, calls, got)
				}
				return
			}
			code := cancelBooking(t.Context(), db.DB, user, row, "", nil, false)
			if code != tc.want || calls != 2 {
				t.Fatalf("release status %d, calls %d", code, calls)
			}
			if code == 200 {
				saved := db.Commands[len(db.Commands)-1].Lookup("updates", "0", "u").Document()
				if saved.Lookup("status").StringValue() != "released" || saved.Lookup("bookingStatus").StringValue() != "cancelled" ||
					saved.Lookup("refundStatus").StringValue() != "none" || saved.Lookup("refundedAmount").Type != bson.TypeNull ||
					saved.Lookup("refundNote").Type != bson.TypeNull || saved.Lookup("accountedSpentAmount").Double() != 0 {
					t.Errorf("release: %v", saved)
				}
			}
		})
	}
}

func TestRefundBookingCancellationBoundaries(t *testing.T) {
	ctx := t.Context()
	user := bson.M{"userId": "nova"}
	for _, p := range []bson.M{nil, {"bookingStatus": "cancelled"}, {"refundStatus": "full"}} {
		if code := cancelBooking(ctx, nil, user, p, "", nil, false); code != 200 {
			t.Errorf("already closed: %d", code)
		}
	}
	for _, state := range []string{"authorized", "released", "captured", "partially_refunded"} {
		t.Run(state, func(t *testing.T) {
			p := refundPayment()
			p["status"], p["affiliateAttributionResolved"], p["accountedSpentAmount"] = state, true, 3200.0
			if state == "released" {
				p["accountedSpentAmount"] = 0.0
			}
			db := testdb.Offline(t, testdb.Written(1))
			code := cancelBooking(ctx, db.DB, user, p, "", nil, false)
			if state == "captured" || state == "partially_refunded" {
				if code != 409 || len(db.Commands) != 0 {
					t.Fatalf("captured without authorization: %d, writes %d", code, len(db.Commands))
				}
				return
			}
			if code != 200 || p["status"] != state || p["bookingStatus"] != "cancelled" || p["refundStatus"] != "none" ||
				p["refundedAmount"] != nil || p["refundedAtIso"] != nil {
				t.Errorf("cancel %s: %d, %v", state, code, p)
			}
			if (state == "authorized") != (p["refundNote"] == "Authorization release pending.") {
				t.Errorf("release note %v", p["refundNote"])
			}
		})
	}
	p := refundPayment()
	p["gatewayAuthorizationId"], p["provider"] = "auth", "missing"
	if code := cancelBooking(ctx, nil, user, p, "", nil, false); code != 400 {
		t.Fatalf("unavailable gateway: %d", code)
	}
}

func TestRefundBookingPolicyFallbackAndWindow(t *testing.T) {
	for _, tc := range []struct {
		name, kind, note string
		paid             float64
		past             bool
	}{
		{"zero", "", "did not charge", 0, false},
		{"no policy", "", "No cancellation reimbursement", 80, false},
		{"outside window", "full", "outside", 80, true},
		{"nonrefundable", "none", "No refund", 80, false},
		{"full", "full", "Full refund", 80, false},
		{"fixed amount", "fixed_amount", "Refund 50.0 when", 80, false},
		{"partial", "percent", "Refund 50.0%", 80, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := refundPayment()
			p["provider"], p["status"], p["amount"], p["accountedSpentAmount"] = "cash", "approved", tc.paid, tc.paid
			start := text(p, "bookingStartAtIso")
			if tc.past {
				start = "2020-03-01T10:00:00Z"
			}
			var policy any
			if tc.kind != "" {
				rule := bson.M{"id": "partial-1d", "refundKind": tc.kind, "refundValue": 50.0, "offsetUnit": "days", "offsetValue": int32(1)}
				policy = bson.M{"enabled": true, "rules": bson.A{rule}}
			}
			delete(p, "bookingStartAtIso")
			delete(p, "cancellationPolicy")
			positive := tc.kind != "" && tc.kind != "none" && !tc.past
			replies := []bson.D{testdb.Written(1)}
			if positive {
				row := testdb.Rows("payments", p)
				replies = []bson.D{row, testdb.Rows("users"), row, testdb.Written(1), testdb.Rows("payments"), testdb.Written(1), testdb.Written(1), testdb.Written(1), testdb.Written(1)}
			}
			db := testdb.Offline(t, replies...)
			if code := cancelBooking(t.Context(), db.DB, nil, p, start, policy, false); code != 200 {
				t.Fatalf("cancel status %d after %d commands", code, len(db.Commands))
			}
			saved := db.Commands[len(db.Commands)-1].Lookup("updates", "0", "u").Document()
			if saved.Lookup("bookingStatus").StringValue() != "cancelled" || !strings.Contains(saved.Lookup("refundNote").StringValue(), tc.note) {
				t.Errorf("cancellation: %s", saved)
			}
			if positive {
				amount := map[string]float64{"full": 80, "fixed_amount": 50, "percent": 40}[tc.kind]
				if saved.Lookup("refundedAmount").Double() != amount || saved.Lookup("refundRuleId").StringValue() != "partial-1d" || saved.Lookup("status").StringValue() != "approved" {
					t.Errorf("refund: %s", saved)
				}
			}
		})
	}
}
func TestRefundCancellationUsesSelectedSlotWindow(t *testing.T) {
	p := refundPayment()
	p["status"], p["bookingStatus"] = "captured", "joined"
	policy := p["cancellationPolicy"]
	delete(p, "cancellationPolicy")
	delete(p, "bookingStartAtIso")
	p["affiliateAttributionResolved"], p["accountedSpentAmount"] = true, 3200.0
	event := bson.M{"sourceId": "asset-1", "creatorUserId": "casey", "startAtIso": "2999-01-01T10:00:00Z", "pricing": bson.M{"cancellationPolicy": policy}}
	user := bson.M{"userId": "nova"}
	if code := CancelEventBooking(t.Context(), nil, bson.M{"userId": "casey"}, event, "", false); code != 200 {
		t.Fatalf("creator: %d", code)
	}
	payment := testdb.Rows("payments", p)
	for _, tc := range []struct {
		name, slot string
		replies    []bson.D
		want       int
	}{
		{"lookup failure", "", []bson.D{testdb.Failure()}, 503},
		{"no booking", "", []bson.D{testdb.Rows("payments")}, 200},
		{"event still refundable without authorization", "", []bson.D{payment}, 409},
		{"slot lookup failed", "slot", []bson.D{payment, testdb.Failure()}, 503},
		{"past slot", "slot", []bson.D{payment, testdb.Rows("events", bson.M{"sourceId": "slot", "generated": true, "startAtIso": "2020-03-01T10:00:00Z"}), testdb.Written(1)}, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.replies...)
			if code := CancelEventBooking(t.Context(), db.DB, user, event, tc.slot, false); code != tc.want || len(db.Commands) != len(tc.replies) {
				t.Fatalf("status %d, want %d, commands %d", code, tc.want, len(db.Commands))
			}
			if len(db.Commands) == 3 {
				saved := db.Commands[2].Lookup("updates", "0", "u").Document()
				if saved.Lookup("bookingStatus").StringValue() != "cancelled" || saved.Lookup("refundedAmount").Double() != 0 {
					t.Errorf("past slot: %v", saved)
				}
			}
		})
	}
}
