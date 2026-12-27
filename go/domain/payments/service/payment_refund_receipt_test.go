package service

import (
	"fmt"
	"maps"
	"net/http"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func refundIntent() bson.M {
	row := refundPayment()
	row["currency"], row["amount"], row["provider"] = "EUR", 32.0, "stripe"
	row["status"], row["gatewayAuthorizationId"], row["version"] = "captured", "pi_1", int64(1)
	row["accountedSpentAmount"], row["affiliateAttributionResolved"] = 32.0, true
	row["gatewayRefundStatus"], row["lastGatewayError"] = "requested", "old"
	planRefund(row, 16)
	return row
}

func TestCaptureRefundRejectsMissingInputsAndReusesSuccess(t *testing.T) {
	for _, key := range []string{"gatewayRefundAmount", "gatewayAuthorizationId", "gatewayRefundOperationKey"} {
		row := refundIntent()
		delete(row, key)
		if status := captureRefundReceipt(t.Context(), nil, false, row); status != 409 {
			t.Errorf("missing %s: %d", key, status)
		}
	}
	row := refundIntent()
	row["provider"] = "missing"
	if status := captureRefundReceipt(t.Context(), nil, false, row); status != 400 {
		t.Fatalf("unknown provider: %d", status)
	}
	row["gatewayRefundStatus"] = "succeeded"
	if status := captureRefundReceipt(t.Context(), nil, false, row); status != 200 {
		t.Fatalf("saved receipt: %d", status)
	}
}

func TestCaptureRefundProviderOutcomes(t *testing.T) {
	operator := testdb.Rows("deploymentConfigurations", operatorConfigurationRow(t, "stripe"))
	for _, tc := range []struct {
		name, state string
		lookup      bool
		amount      int
		currency    string
		want        int
	}{
		{"captured", "succeeded", false, 1600, "eur", 200},
		{"retrieve existing", "succeeded", true, 1600, "EUR", 200},
		{"still pending", "pending", true, 1600, "eur", 503},
		{"rejected", "failed", false, 1600, "eur", 502},
		{"cancelled", "canceled", false, 1600, "eur", 502},
		{"unexpected amount", "succeeded", false, 1599, "eur", 409},
		{"unexpected currency", "succeeded", false, 1600, "usd", 409},
		{"unreadable", "invalid", false, 0, "", 502},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := refundIntent()
			if tc.lookup {
				row["gatewayRefundStatus"], row["gatewayRefundId"] = "pending", "re_1"
			}
			calls := 0
			interceptCards(t, func(r *http.Request) string {
				calls++
				if tc.lookup {
					if r.Method != "GET" || r.URL.Path != "/v1/refunds/re_1" || r.Header.Get("Idempotency-Key") != "" {
						t.Errorf("expected lookup, got %s %s", r.Method, r.URL.Path)
					}
				} else if r.Method != "POST" || r.URL.Path != "/v1/refunds" || r.Header.Get("Idempotency-Key") != "refund-request:payment-1:1600" ||
					r.FormValue("amount") != "1600" || r.FormValue("payment_intent") != "pi_1" {
					t.Errorf("unexpected submission: %s %s %v", r.Method, r.URL.Path, r.Form)
				}
				if tc.state == "invalid" {
					return "{"
				}
				return fmt.Sprintf(`{"id":"re_1","status":%q,"currency":%q,"amount":%d,"payment_intent":"pi_1"}`, tc.state, tc.currency, tc.amount)
			})
			db := testdb.Offline(t, operator, testdb.Rows("payments", row), testdb.Written(1))
			status := captureRefundReceipt(t.Context(), db.DB, false, row)
			if status != tc.want || calls != 1 {
				t.Fatalf("status %d, want %d, provider calls %d", status, tc.want, calls)
			}
			if tc.want == 409 || tc.state == "invalid" {
				if len(db.Commands) != 1 {
					t.Errorf("invalid receipt reached storage: %d commands", len(db.Commands))
				}
				return
			}
			saved := db.Commands[2].Lookup("updates", "0", "u").Document()
			state := tc.state
			if state == "canceled" {
				state = "failed"
			}
			if saved.Lookup("gatewayRefundId").StringValue() != "re_1" || saved.Lookup("gatewayRefundStatus").StringValue() != state {
				t.Fatalf("receipt: %s", saved)
			}
			if state == "succeeded" {
				if saved.Lookup("lastGatewayError").Type != 0 {
					t.Error("successful receipt retained stale error")
				}
			} else if saved.Lookup("lastGatewayError").StringValue() != tc.state {
				t.Error("missing provider status")
			}
		})
	}
}

func TestCaptureRefundRetriesOnlyStorageAndProtectsLaterRefund(t *testing.T) {
	operator := testdb.Rows("deploymentConfigurations", operatorConfigurationRow(t, "stripe"))
	current := testdb.Rows("payments", refundIntent())
	newer := refundIntent()
	planRefund(newer, 32)
	outstanding := testdb.Rows("payments", maps.Clone(newer))
	newer["refundedAmount"] = 32.0
	complete := testdb.Rows("payments", newer)
	for _, tc := range []struct {
		name    string
		replies []bson.D
		want    int
	}{
		{"first conflict", []bson.D{current, testdb.Written(0), current, testdb.Written(1)}, 200},
		{"conflict limit", []bson.D{current, testdb.Written(0), current, testdb.Written(0), current, testdb.Written(0)}, 409},
		{"lost record", []bson.D{testdb.Rows("payments")}, 404},
		{"write failed", []bson.D{current, testdb.Failure()}, 503},
		{"later operation", []bson.D{outstanding}, 409},
		{"covered by later operation", []bson.D{complete}, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			interceptCards(t, func(r *http.Request) string {
				calls++
				return `{"id":"re_1","status":"succeeded","amount":1600,"currency":"eur","payment_intent":"pi_1"}`
			})
			db := testdb.Offline(t, append([]bson.D{operator}, tc.replies...)...)
			status := captureRefundReceipt(t.Context(), db.DB, false, refundIntent())
			if status != tc.want || calls != 1 || len(db.Commands) != 1+len(tc.replies) {
				t.Fatalf("status %d, want %d, provider calls %d, commands %d", status, tc.want, calls, len(db.Commands))
			}
		})
	}
}
func TestRefundFinishesRecordedReceiptWithoutAnotherGatewayCall(t *testing.T) {
	intent := refundIntent()
	intent["gatewayRefundStatus"], intent["gatewayRefundId"] = "succeeded", "re_1"
	current := testdb.Rows("payments", intent)
	covered := maps.Clone(intent)
	covered["refundedAmount"] = 16.0
	missing := testdb.Rows("payments")
	for _, tc := range []struct {
		name    string
		replies []bson.D
		want    int
	}{
		{"already complete", []bson.D{testdb.Rows("payments", covered)}, 200},
		{"missing payment", []bson.D{missing}, 404},
		{"payment write failed", []bson.D{current, testdb.Failure()}, 503},
		{"history lookup failed", []bson.D{current, testdb.Written(1), testdb.Failure()}, 503},
		{"history insert failed", []bson.D{current, testdb.Written(1), missing, testdb.Failure()}, 503},
		{"retry after conflict", []bson.D{current, testdb.Written(0), current, testdb.Written(1), missing, testdb.Written(1), testdb.Written(1), testdb.Written(1)}, 200},
		{"three conflicts", []bson.D{current, testdb.Written(0), current, testdb.Written(0), current, testdb.Written(0)}, 409},
	} {
		t.Run(tc.name, func(t *testing.T) {
			interceptCards(t, func(*http.Request) string { t.Fatal("retried a recorded refund"); return "" })
			db := testdb.Offline(t, tc.replies...)
			result, status := finishCapturedRefund(t.Context(), db.DB, nil, false, intent, "2026-03-01T10:00:00Z")
			if status != tc.want || len(db.Commands) != len(tc.replies) {
				t.Fatalf("status %d, want %d, commands %d", status, tc.want, len(db.Commands))
			}
			if status == 200 && result["refundedAmount"] != 16.0 {
				t.Errorf("refunded %v", result["refundedAmount"])
			}
		})
	}
	delete(intent, "gatewayRefundStatus")
	delete(intent, "gatewayAuthorizationId")
	if _, status := finishCapturedRefund(t.Context(), nil, nil, false, intent, ""); status != 409 {
		t.Fatalf("missing authorization: %d", status)
	}
}

func TestRefundNoReceiptBeforeRecordingIntent(t *testing.T) {
	p := refundIntent()
	for _, key := range []string{"gatewayRefundStatus", "gatewayRefundOperationKey", "gatewayRefundAmount", "gatewayRefundTargetAmount"} {
		delete(p, key)
	}
	p["gatewayAuthorizationId"] = "pi_1"
	row := testdb.Rows("payments", p)
	for _, tc := range []struct {
		name string
		rows []bson.D
		want int
	}{
		{"missing payment", []bson.D{testdb.Rows("payments")}, 404},
		{"missing profile store", []bson.D{row, testdb.Failure()}, 503},
		{"version conflict", []bson.D{row, testdb.Rows("users"), testdb.Written(0)}, 409},
		{"failed intent", []bson.D{row, testdb.Rows("users"), testdb.Failure()}, 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			interceptCards(t, func(*http.Request) string { t.Fatal("gateway called without a saved intent"); return "" })
			db := testdb.Offline(t, tc.rows...)
			_, status := approvePolicyRefund(t.Context(), db.DB, false, "payment-1", "", 16, "", "", "")
			if status != tc.want || len(db.Commands) != len(tc.rows) {
				t.Fatalf("status %d, want %d, commands %d", status, tc.want, len(db.Commands))
			}
		})
	}
}
func TestRefundRecoversEarlierReceiptBeforeReturningOutstandingAmount(t *testing.T) {
	// PaymentServiceTest.fullRefundAfterPolicyPartialRefundSendsOnlyTheRemainingAmountAndReplaysOnce
	operator := testdb.Rows("deploymentConfigurations", operatorConfigurationRow(t, "stripe"))
	p := refundIntent()
	p["amount"], p["accountedSpentAmount"] = 100.0, 100.0
	planRefund(p, 25)
	p["gatewayRefundId"], p["gatewayRefundStatus"] = "re_partial", "succeeded"
	intent := maps.Clone(p)
	setRefundAmount(intent, 25, "EUR", "2026-03-01T10:00:00Z")
	planRefund(intent, 100)
	intent["version"], intent["gatewayRefundStatus"] = int64(3), "requested"
	delete(intent, "gatewayRefundId")
	receipt := maps.Clone(intent)
	receipt["version"], receipt["gatewayRefundId"], receipt["gatewayRefundStatus"] = int64(4), "re_remaining", "succeeded"
	calls := 0
	interceptCards(t, func(r *http.Request) string {
		calls++
		if r.Method != "POST" || r.URL.Path != "/v1/refunds" || r.FormValue("amount") != "7500" ||
			r.Header.Get("Idempotency-Key") != "refund-request:payment-1:10000" {
			t.Fatalf("unexpected refund: %s %s %v", r.Method, r.URL.Path, r.Form)
		}
		return `{"id":"re_remaining","status":"succeeded","amount":7500,"currency":"eur","payment_intent":"pi_1"}`
	})
	db := testdb.Offline(t,
		testdb.Rows("payments", p), testdb.Rows("users"),
		testdb.Rows("payments", p), testdb.Written(1), // Finish the saved 25 EUR receipt.
		testdb.Rows("payments"), testdb.Written(1), testdb.Written(1), testdb.Written(1),
		testdb.Written(1), operator, testdb.Rows("payments", intent), testdb.Written(1), // Save the new intent and receipt.
		testdb.Rows("payments", receipt), testdb.Written(1),
		testdb.Rows("payments"), testdb.Written(1), testdb.Written(1), testdb.Written(1))
	got, code := approvePolicyRefund(t.Context(), db.DB, false, "payment-1", "2026-03-01T10:00:00Z", 100, "EUR", "", "")
	if code != 200 || calls != 1 || got["gatewayRefundId"] != "re_remaining" || got["refundedAmount"] != 100.0 || got["refundStatus"] != "full" {
		t.Fatalf("completion: status %d, calls %d, commands %d", code, calls, len(db.Commands))
	}
	next := db.Commands[8].Lookup("updates", "0", "u").Document()
	if next.Lookup("gatewayRefundId").Type != 0 || next.Lookup("gatewayRefundAmount").Double() != 75 || next.Lookup("gatewayRefundTargetAmount").Double() != 100 {
		t.Errorf("intent reused old receipt: %v", next)
	}
	partial := db.Commands[5].Lookup("documents", "0").Document()
	final := db.Commands[15].Lookup("documents", "0").Document()
	if partial.Lookup("_id").StringValue() != "refund:payment-1" || partial.Lookup("gatewayRefundId").StringValue() != "re_partial" || partial.Lookup("amount").Double() != 25 ||
		final.Lookup("_id").StringValue() != "refund:payment-1:10000" || final.Lookup("gatewayRefundId").StringValue() != "re_remaining" || final.Lookup("amount").Double() != 75 {
		t.Fatalf("refund history: %s, %s", partial, final)
	}
	var history bson.M
	if err := bson.Unmarshal(final, &history); err != nil {
		t.Fatal(err)
	}
	replay := testdb.Offline(t, testdb.Rows("payments", got), testdb.Rows("users"), testdb.Rows("payments", history), testdb.Rows("payments", history))
	_, code = approvePolicyRefund(t.Context(), replay.DB, false, "payment-1", "", 100, "EUR", "", "")
	if code != 200 || calls != 1 {
		t.Fatalf("replay: status %d, gateway calls %d", code, calls)
	}
	for _, cmd := range replay.Commands {
		if cmd.Lookup("find").Type == 0 {
			t.Errorf("replay was not read-only: %v", cmd)
		}
	}
}

func TestRefundFailedRecoveryNeverAdvancesToNewOperation(t *testing.T) {
	current := refundIntent()
	current["gatewayRefundStatus"] = "succeeded"
	for _, tc := range []struct {
		name     string
		recorded bool
	}{
		{"missing receipt record", false}, {"history unavailable", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := maps.Clone(current)
			if tc.recorded {
				setRefundAmount(p, 16, "EUR", "2026-03-01T10:00:00Z")
			}
			db := testdb.Offline(t, testdb.Rows("payments", p), testdb.Rows("users"), testdb.Failure())
			if _, status := approvePolicyRefund(t.Context(), db.DB, false, "payment-1", "", 32, "EUR", "", ""); status != 503 || len(db.Commands) != 3 {
				t.Fatalf("status %d after %d commands", status, len(db.Commands))
			}
		})
	}
}

func TestRefundCancellationCannotCompleteWithoutApprovedLedger(t *testing.T) {
	p := refundIntent()
	p["provider"], p["status"] = "missing", "authorized"
	delete(p, "gatewayRefundOperationKey")
	db := testdb.Offline(t, testdb.Rows("payments", p), testdb.Rows("users"))
	if _, status := completeEventCancellation(t.Context(), db.DB, false, p, changedTermsRule); status != 400 || len(db.Commands) != 2 {
		t.Fatalf("unknown provider: %d", status)
	}
	p["status"] = "approved"
	db = testdb.Offline(t, testdb.Failure())
	if status := cancelBooking(t.Context(), db.DB, nil, p, "", nil, false); status != 503 || p["bookingStatus"] == "cancelled" {
		t.Fatalf("cancel on failed read: %d", status)
	}
	p["refundedAmount"] = 16.0
	request := refundRequestRow("pending")
	request["refundedAmount"] = 16.0
	p["gatewayRefundTargetAmount"] = 16.0
	selected, row := testdb.Rows("payments", request), testdb.Rows("payments", p)
	db = testdb.Offline(t, selected, row, selected, row, testdb.Rows("users"))
	box := new(refundOutbox)
	if _, status := ApproveRefund(t.Context(), db.DB, box, "casey", "refund:payment-1", false); status != 409 || len(box.intents) != 0 {
		t.Fatalf("approval with missing timestamp: %d", status)
	}
}
