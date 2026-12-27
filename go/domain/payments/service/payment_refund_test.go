package service

import (
	"context"
	"errors"
	"testing"
	"time"

	notify "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/api"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

type refundOutbox struct {
	notify.NotificationDelivery
	intents []notify.NotificationIntent
	fail    bool
}

func (box *refundOutbox) Enqueue(_ context.Context, n notify.NotificationIntent) (*notify.Receipt, error) {
	box.intents = append(box.intents, n)
	if box.fail {
		return nil, errors.New("outbox unavailable")
	}
	return &notify.Receipt{ID: "receipt"}, nil
}

// Same payer, recipient, amount and cancellation window as PaymentRefundServiceTest.
func refundPayment() bson.M {
	return bson.M{"_id": "payment-1", "userId": "nova", "recipientUserId": "casey", "sourceId": "asset-1",
		"receiptPayerName": "Nova", "receiptRecipientName": "Casey", "provider": "barion", "status": "authorized", "auditKind": "payment",
		"amount": 3200.0, "currency": "HUF", "bookingStartAtIso": time.Now().UTC().Add(48 * time.Hour).Format(time.RFC3339),
		"cancellationPolicy": bson.M{"enabled": true, "rules": bson.A{bson.M{
			"id": "qa-refund", "offsetUnit": "days", "offsetValue": int32(1), "refundKind": "percent", "refundValue": 50.0}}},
	}
}
func refundRequestRow(status string) bson.M {
	return bson.M{"_id": "refund:payment-1", "userId": "nova", "recipientUserId": "casey", "sourceId": "asset-1",
		"receiptPayerName": "Nova", "receiptRecipientName": "Casey", "status": "refund_requested", "auditKind": "refund", "supersedesPaymentId": "payment-1",
		"amount": 1600.0, "currency": "HUF", "refundCurrency": "HUF", "refundedAmount": 1600.0,
		"refundRuleId": "qa-refund", "refundRequestStatus": status, "version": int64(2)}
}

func refundReadback(payment bson.M) []bson.D {
	return []bson.D{
		testdb.Rows("payments", payment), testdb.Rows("payments", payment),
		testdb.Rows("users", bson.M{"paymentRefundsPending": int32(1)}), testdb.Rows("users"),
		testdb.Rows("exchangeRates"), testdb.Rows("payments"),
	}
}

func TestRefundRequiresParticipantAndPayment(t *testing.T) {
	payment := testdb.Rows("payments", refundPayment())
	for _, tc := range []struct {
		name, actor, id string
		approve         bool
		replies         []bson.D
		want            int
	}{
		{"missing payer", "", "payment-1", false, nil, 400},
		{"blank payer", "   ", "payment-1", false, nil, 400},
		{"blank owner", "   ", "payment-1", true, nil, 400},
		{"missing owner", "", "payment-1", true, nil, 400},
		{"missing payment", "nova", "   ", false, nil, 400},
		{"missing approval payment", "casey", "", true, nil, 400},
		{"unknown payment", "nova", "missing", false, []bson.D{testdb.Rows("payments")}, 404},
		{"unknown request", "casey", "missing", true, []bson.D{testdb.Rows("payments")}, 404},
		{"missing original", "casey", "refund:payment-1", true, []bson.D{testdb.Rows("payments", refundRequestRow("pending")), testdb.Rows("payments")}, 404},
		{"failed lookup", "nova", "payment-1", false, []bson.D{testdb.Failure()}, 503},
		{"unrelated requester", "other", "payment-1", false, []bson.D{payment}, 403},
		{"unrelated approver", "other", "payment-1", true, []bson.D{payment, payment}, 403},
		{"missing history", "casey", "payment-1", true, []bson.D{payment, payment, testdb.Rows("payments")}, 409},
		{"failed history lookup", "casey", "payment-1", true, []bson.D{payment, payment, testdb.Failure()}, 503},
		{"rejected history", "casey", "payment-1", true, []bson.D{payment, payment, testdb.Rows("payments", refundRequestRow("rejected"))}, 409},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.replies...)
			box := new(refundOutbox)
			action := RequestRefund
			if tc.approve {
				action = ApproveRefund
			}
			got, status := action(t.Context(), db.DB, box, tc.actor, tc.id, false)
			if status != tc.want || got != nil || len(box.intents) != 0 || len(db.Commands) != len(tc.replies) {
				t.Fatalf("status %d, want %d, %d commands, %d notifications", status, tc.want, len(db.Commands), len(box.intents))
			}
		})
	}
}

func TestRequestRefundNotifiesOnlyAfterPendingRecordAndCounter(t *testing.T) {
	payment := refundPayment()
	replies := []bson.D{testdb.Rows("payments", payment), testdb.Rows("payments"), testdb.Written(1), testdb.Written(1),
		testdb.Rows("users", bson.M{"workspaceGroupId": "group-1"})}
	db := testdb.Offline(t, append(replies, refundReadback(payment)...)...)
	box := new(refundOutbox)
	got, status := RequestRefund(t.Context(), db.DB, box, " nova ", " payment-1 ", false)
	if status != 200 || len(box.intents) != 1 {
		t.Fatalf("status %d, commands %d, notifications %d", status, len(db.Commands), len(box.intents))
	}
	item := got["item"].(bson.M)
	if item["id"] != "refund:payment-1" || item["amount"] != 1600.0 || item["refundRequestStatus"] != "pending" || item["direction"] != "income" {
		t.Fatalf("refund item: %v", item)
	}
	saved := db.Commands[2].Lookup("documents", "0").Document()
	if saved.Lookup("supersedesPaymentId").StringValue() != "payment-1" || saved.Lookup("refundRequestedByUserId").StringValue() != "nova" ||
		saved.Lookup("refundRuleId").StringValue() != "qa-refund" || saved.Lookup("refundedAmount").Double() != 1600 {
		t.Errorf("request: %s", saved)
	}
	counter := db.Commands[3].Lookup("updates", "0").Document()
	if counter.Lookup("q", "userId").StringValue() != "casey" || counter.Lookup("u", "$inc", "paymentRefundsPending").AsInt64() != 1 {
		t.Errorf("pending counter: %s", counter)
	}
	n := box.intents[0]
	if n.Type != "payment-refund-requested" || n.EntityID != "payment-1" || n.CreatedUser != "nova" ||
		len(n.RecipientUserIDs) != 1 || n.RecipientUserIDs[0] != "casey" || n.Payload["refundCurrency"] != "HUF" ||
		n.Payload["workspaceGroupId"] != "group-1" || n.Payload["notification_title_key"] != "notification.kind.payment-refund-requested.title" {
		t.Errorf("notification: %+v", n)
	}
}
func TestRequestRefundRejectsIneligibleAndDuplicateRequests(t *testing.T) {
	for _, tc := range []struct {
		name    string
		field   string
		value   any
		changed bool
	}{
		{"missing recipient", "recipientUserId", "", false},
		{"self payment", "recipientUserId", "nova", false},
		{"released", "status", "released", false},
		{"audit revision", "auditKind", "refund", false},
		{"unchanged terms", "eventChangeRefundEligible", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := refundPayment()
			p[tc.field] = tc.value
			db := testdb.Offline(t, testdb.Rows("payments", p))
			if _, status := RequestRefund(t.Context(), db.DB, nil, "nova", "payment-1", tc.changed); status != 409 || len(db.Commands) != 1 {
				t.Fatalf("status %d, commands %d", status, len(db.Commands))
			}
		})
	}
	for _, state := range []string{"pending", "approved", "rejected"} {
		t.Run(state, func(t *testing.T) {
			p, request := refundPayment(), refundRequestRow(state)
			replies := []bson.D{testdb.Rows("payments", p), testdb.Rows("payments", request)}
			if state != "rejected" {
				replies = append(replies, refundReadback(p)...)
			}
			db := testdb.Offline(t, replies...)
			box := new(refundOutbox)
			got, status := RequestRefund(t.Context(), db.DB, box, "nova", "payment-1", false)
			if state == "rejected" {
				if status != 409 || got != nil {
					t.Fatalf("rejected: %d", status)
				}
			} else if status != 200 || got["item"].(bson.M)["refundRequestStatus"] != state {
				t.Fatalf("existing %s: %d", state, status)
			}
			if len(box.intents) != 0 {
				t.Fatal("duplicate notification")
			}
			for _, cmd := range db.Commands {
				if cmd.Lookup("insert").Type != 0 || cmd.Lookup("update").Type != 0 {
					t.Fatalf("replay wrote %v", cmd)
				}
			}
		})
	}
}

func TestRequestRefundFailureOrder(t *testing.T) {
	p := refundPayment()
	owner := testdb.Rows("users")
	for _, tc := range []struct {
		name          string
		afterRead     []bson.D
		want          int
		notifications int
	}{
		{"history", []bson.D{testdb.Failure()}, 503, 0},
		{"insert", []bson.D{testdb.Rows("payments"), testdb.Failure()}, 503, 0},
		{"concurrent insert", []bson.D{testdb.Rows("payments"), testdb.DuplicateKey()}, 409, 0},
		{"counter", []bson.D{testdb.Rows("payments"), testdb.Written(1), testdb.Failure()}, 503, 0},
		{"workspace", []bson.D{testdb.Rows("payments"), testdb.Written(1), testdb.Written(1), testdb.Failure()}, 503, 0},
		{"outbox", []bson.D{testdb.Rows("payments"), testdb.Written(1), testdb.Written(1), owner}, 503, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, append([]bson.D{testdb.Rows("payments", p)}, tc.afterRead...)...)
			box := &refundOutbox{fail: true}
			_, status := RequestRefund(t.Context(), db.DB, box, "nova", "payment-1", false)
			if status != tc.want || len(box.intents) != tc.notifications || len(db.Commands) != 1+len(tc.afterRead) {
				t.Fatalf("status %d, %d commands, %d notifications", status, len(db.Commands), len(box.intents))
			}
		})
	}
}

func TestRequestRefundChangedTermsKeepsOriginalAndRemainingAmountsSeparate(t *testing.T) {
	p := refundPayment()
	p["eventChangeRefundEligible"] = true
	p["refundedAmount"] = 1200.0
	p["status"] = "partially_refunded"
	for _, tc := range []struct {
		name              string
		pending, conflict bool
	}{
		{"new", false, false}, {"upgrade pending", true, false}, {"concurrent update", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			replies := []bson.D{testdb.Rows("payments", p)}
			box := new(refundOutbox)
			if tc.pending {
				request := refundRequestRow("pending")
				request["_id"] = "refund:payment-1:320000"
				n := 1
				if tc.conflict {
					n = 0
				}
				replies = append(replies, testdb.Rows("payments", request), testdb.Written(n))
			} else {
				replies = append(replies, testdb.Rows("payments"), testdb.Written(1), testdb.Written(1), testdb.Rows("users"))
			}
			db := testdb.Offline(t, append(replies, refundReadback(p)...)...)
			got, status := RequestRefund(t.Context(), db.DB, box, "nova", "payment-1", true)
			if tc.conflict {
				if status != 409 || len(box.intents) != 0 || len(db.Commands) != 3 {
					t.Fatalf("conflicting upgrade: %d", status)
				}
				return
			}
			if status != 200 || got["item"].(bson.M)["amount"] != 2000.0 {
				t.Fatalf("remaining amount: %v, %d", got, status)
			}
			var saved bson.Raw
			if tc.pending {
				if len(box.intents) != 0 {
					t.Fatal("upgraded request was notified twice")
				}
				saved = db.Commands[2].Lookup("updates", "0", "u").Document()
			} else {
				if len(box.intents) != 1 {
					t.Fatalf("new request notified %d times", len(box.intents))
				}
				saved = db.Commands[2].Lookup("documents", "0").Document()
			}
			if saved.Lookup("_id").StringValue() != "refund:payment-1:320000" ||
				saved.Lookup("gatewayRefundTargetAmount").Double() != 3200 || saved.Lookup("refundedAmount").Double() != 2000 ||
				saved.Lookup("refundRuleId").StringValue() != "event-terms-changed" {
				t.Fatalf("saved request: %s", saved)
			}
		})
	}
}

func TestApproveRefundPreviouslyApprovedIsReadOnly(t *testing.T) {
	p, approved := refundPayment(), refundRequestRow("approved")
	for _, selected := range []bson.M{p, approved} {
		t.Run(paymentID(selected), func(t *testing.T) {
			reads := []bson.D{testdb.Rows("payments", selected), testdb.Rows("payments", p), testdb.Rows("payments", approved)}
			db := testdb.Offline(t, append(reads, refundReadback(p)...)...)
			box := new(refundOutbox)
			got, status := ApproveRefund(t.Context(), db.DB, box, " casey ", paymentID(selected), false)
			if status != 200 || got["item"].(bson.M)["canApproveRefund"] != false || len(box.intents) != 0 {
				t.Fatalf("replayed approval: %d, %d notifications", status, len(box.intents))
			}
			for _, cmd := range db.Commands {
				if cmd.Lookup("update").Type != 0 || cmd.Lookup("insert").Type != 0 {
					t.Fatalf("replay wrote %v", cmd)
				}
			}
		})
	}
}
func TestApproveRefundSettlesOnceBeforeNotifyingPayer(t *testing.T) {
	for _, changed := range []bool{false, true} {
		name := "policy"
		if changed {
			name = "changed terms"
		}
		t.Run(name, func(t *testing.T) {
			p, request := refundPayment(), refundRequestRow("pending")
			p["provider"], p["accountedSpentAmount"], p["version"] = "cash", 3200.0, int64(1)
			amount := 1600.0
			if changed {
				p["eventChangeRefundEligible"] = true
				request["refundRuleId"] = changedTermsRule
				amount = 3200
			}
			row := testdb.Rows("payments", p)
			pending := testdb.Rows("payments", request)
			settled := refundRequestRow("approved")
			settled["status"], settled["amount"], settled["refundedAmount"] = "refunded", amount, amount
			settled["version"], settled["refundRuleId"] = int64(3), request["refundRuleId"]
			replies := []bson.D{
				pending, row, pending, // Select the request, then reload both records under the payment lock.
				row, testdb.Rows("users"), row, testdb.Written(1), // Record the approved amount on the original.
				pending, testdb.Written(1), testdb.Written(1), testdb.Written(1), testdb.Written(1), // History, counter and both totals.
			}
			if changed {
				replies = append(replies, testdb.Written(1))
			}
			replies = append(replies, testdb.Rows("payments", settled), testdb.Written(1), testdb.Rows("users"))
			db := testdb.Offline(t, append(replies, refundReadback(p)...)...)
			box := new(refundOutbox)
			got, status := ApproveRefund(t.Context(), db.DB, box, "casey", "refund:payment-1", false)
			if status != 200 || len(box.intents) != 1 {
				t.Fatalf("status %d after %d commands, %d notifications", status, len(db.Commands), len(box.intents))
			}
			item := got["item"].(bson.M)
			if item["amount"] != amount || item["refundRequestStatus"] != "approved" || item["canApproveRefund"] != false {
				t.Fatalf("approved: %v", item)
			}
			payment := db.Commands[6].Lookup("updates", "0", "u").Document()
			if payment.Lookup("refundedAmount").Double() != amount || payment.Lookup("refundRequestStatus").Type != 0 {
				t.Errorf("original: %s", payment)
			}
			history := db.Commands[8].Lookup("updates", "0", "u").Document()
			if history.Lookup("status").StringValue() != "refunded" || history.Lookup("refundRequestStatus").StringValue() != "approved" ||
				history.Lookup("accountedSpentAmount").Double() != amount {
				t.Errorf("history: %s", history)
			}
			counter := db.Commands[9].Lookup("updates", "0").Document()
			if counter.Lookup("q", "userId").StringValue() != "casey" || counter.Lookup("q", "paymentRefundsPending", "$gt").AsInt64() != 0 ||
				counter.Lookup("u", "$inc", "paymentRefundsPending").AsInt64() != -1 {
				t.Errorf("counter: %s", counter)
			}
			totals := map[string]float64{}
			for _, cmd := range db.Commands[10:12] {
				update := cmd.Lookup("updates", "0").Document()
				uid := update.Lookup("q", "userId").StringValue()
				field := map[string]string{"casey": "paymentSpentTotals.HUF", "nova": "paymentIncomeTotals.HUF"}[uid]
				totals[uid] = update.Lookup("u", "$inc", field).Double()
			}
			if totals["casey"] != amount || totals["nova"] != amount {
				t.Errorf("projected totals: %v", totals)
			}
			if changed {
				update := db.Commands[12].Lookup("updates", "0", "u").Document()
				if update.Lookup("bookingStatus").StringValue() != "cancelled" || update.Lookup("eventChangeRefundEligible").Boolean() {
					t.Errorf("event status: %s", update)
				}
			}
			last := db.Commands[len(replies)-2].Lookup("updates", "0", "u").Document()
			if last.Lookup("refundReviewedByUserId").StringValue() != "casey" || last.Lookup("refundReviewedAtIso").StringValue() == "" {
				t.Errorf("missing review: %v", last)
			}
			n := box.intents[0]
			if n.Type != "payment-refund-approved" || n.CreatedUser != "casey" || len(n.RecipientUserIDs) != 1 ||
				n.RecipientUserIDs[0] != "nova" || n.Payload["refundRequestStatus"] != "approved" || n.Payload["notification_message_key"] != "notification.kind.payment-refund-approved.message" {
				t.Errorf("notification: %+v", n)
			}
		})
	}
}

func TestSaveRefundHistoryOnlyRecordsIncrementAndSkipsExistingReceipt(t *testing.T) {
	p := refundPayment()
	p["refundedAmount"] = 1200.0
	planRefund(p, 3200)
	setRefundAmount(p, 3200, "HUF", "2026-03-01T10:00:00Z")
	db := testdb.Offline(t, testdb.Rows("payments"), testdb.Written(1), testdb.Written(1), testdb.Written(1))
	saved, status := saveRefundHistory(t.Context(), db.DB, p)
	if status != 200 || saved["_id"] != "refund:payment-1:320000" || saved["amount"] != 2000.0 || saved["accountedSpentAmount"] != 2000.0 ||
		saved["gatewayRefundTargetAmount"] != 3200.0 || saved["refundStatus"] != "full" {
		t.Fatalf("increment: %v, %d", saved, status)
	}
	replay := testdb.Offline(t, testdb.Rows("payments", saved))
	existing, status := saveRefundHistory(t.Context(), replay.DB, p)
	if status != 200 || existing["amount"] != 2000.0 || len(replay.Commands) != 1 {
		t.Fatalf("replayed increment: %v, %d", existing, status)
	}
}
func TestRefundRejectsMissingAmountOrInvalidPolicyBeforeWriting(t *testing.T) {
	for _, tc := range []struct {
		name   string
		policy any
		want   int
	}{
		{"invalid policy", bson.M{"rules": "corrupt"}, 503},
		{"no refund", nil, 409},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := refundPayment()
			p["cancellationPolicy"] = tc.policy
			db := testdb.Offline(t, testdb.Rows("payments", p), testdb.Rows("payments"))
			if _, code := RequestRefund(t.Context(), db.DB, nil, "nova", "payment-1", false); code != tc.want || len(db.Commands) != 2 {
				t.Fatalf("request: %d", code)
			}
			if tc.policy != nil {
				p["status"] = "captured"
				if code := cancelBooking(t.Context(), nil, nil, p, "", nil, false); code != 503 {
					t.Fatalf("cancel with invalid policy: %d", code)
				}
			}
		})
	}
	db := testdb.Offline(t, testdb.Rows("payments", refundPayment()))
	if _, code := approvePolicyRefund(t.Context(), db.DB, false, "payment-1", "", 0, "", "", ""); code != 409 {
		t.Fatalf("zero amount: %d", code)
	}
	for _, p := range []bson.M{nil, {"refundedAmount": 1.0}, {"refundedAmount": 1.0, "refundedAtIso": "2026-03-01T12:00:00Z"}} {
		if r, code := saveRefundHistory(t.Context(), nil, p); code != 200 || r != nil {
			t.Errorf("incomplete payment produced a refund: %v, %d", r, code)
		}
	}
}

func TestApproveRefundStopsAtFailedWrite(t *testing.T) {
	p, request := refundPayment(), refundRequestRow("pending")
	p["provider"], p["accountedSpentAmount"] = "cash", 3200.0
	row := testdb.Rows("payments", p)
	pending := testdb.Rows("payments", request)
	settled := refundRequestRow("approved")
	settled["status"] = "refunded"
	prefix := []bson.D{pending, row, pending, row, testdb.Rows("users"), row, testdb.Written(1), pending,
		testdb.Written(1), testdb.Written(1), testdb.Written(1), testdb.Written(1), testdb.Rows("payments", settled), testdb.Written(1), testdb.Rows("users")}
	for _, tc := range []struct {
		name   string
		failAt int
	}{
		{"reload", 5}, {"original", 6}, {"history", 8}, {"counter", 9}, {"totals", 10}, {"receipt", 12}, {"review", 13}, {"workspace", 14},
	} {
		t.Run(tc.name, func(t *testing.T) {
			replies := append([]bson.D{}, prefix[:tc.failAt]...)
			db := testdb.Offline(t, append(replies, testdb.Failure())...)
			box := new(refundOutbox)
			_, status := ApproveRefund(t.Context(), db.DB, box, "casey", "refund:payment-1", false)
			if status != 503 || len(db.Commands) != tc.failAt+1 || len(box.intents) > 0 {
				t.Fatalf("status %d, commands %d, notifications %d", status, len(db.Commands), len(box.intents))
			}
		})
	}
}
