package service

import (
	"context"
	"maps"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	notify "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/api"
	"go.mongodb.org/mongo-driver/v2/bson"
)

type receiptDelivery struct {
	refundOutbox
	key string
}

func (d *receiptDelivery) EnqueueOnce(ctx context.Context, key string, n notify.NotificationIntent) (*notify.Receipt, error) {
	d.key = key
	return d.Enqueue(ctx, n)
}

func payHistoryDB(t *testing.T, steps ...bson.D) *testdb.Mock {
	t.Helper()
	db := testdb.Offline(t)
	db.Respond = func(cmd string, body bson.M) bson.D {
		if i := len(db.Commands) - 1; i < len(steps) {
			return steps[i]
		}
		switch cmd {
		case "find", "aggregate":
			return testdb.Rows(body[cmd].(string))
		case "insert", "update":
			return testdb.Written(1)
		default:
			t.Fatalf("unexpected %s", cmd)
			return nil
		}
	}
	return db
}

const receiptRequest = "01ab3401-fdc3-4110-ba48-92c7bb023498"

func cashPayment() bson.M {
	return bson.M{"_id": "cash:r:" + receiptRequest, "userId": "p", "recipientUserId": "r", "amount": 3.0, "currency": "EUR", "receiptNote": "fee", "provider": "cash", "fulfillmentKind": "cash-receipt", "status": "approved", "auditKind": "payment"}
}

func TestReceiptCreationAndReplay(t *testing.T) {
	ctx := t.Context()
	req := CashReceiptRequest{RequestID: receiptRequest, Amount: 3, Currency: "EUR", PayerUserID: "p", Note: " fee "}
	from, to := bson.M{"userId": "p", "name": "P"}, bson.M{"userId": "r", "name": "R"}
	users := payRows(from, to)
	none, fail := payRows(), testdb.Failure()
	if _, code := RecordCashReceipt(ctx, nil, nil, "", req); code != 400 {
		t.Fatal(code)
	}
	for _, tc := range []struct {
		steps []bson.D
		want  int
	}{
		{[]bson.D{fail}, 503}, {[]bson.D{none}, 404}, {[]bson.D{payRows(from)}, 404}, {[]bson.D{payRows(from, bson.M{"userId": "r", "workspaceGroupId": "g"})}, 404},
		{[]bson.D{users, fail}, 503}, {[]bson.D{users, none, none, fail}, 503},
	} {
		if _, code := RecordCashReceipt(ctx, testdb.Offline(t, tc.steps...).DB, nil, "r", req); code != tc.want {
			t.Fatal(tc, code)
		}
	}
	for key, value := range (bson.M{"userId": "other", "recipientUserId": "other", "currency": "USD", "amount": 4.0, "receiptNote": "other", "provider": "other", "status": "deleted"}) {
		p := cashPayment()
		p[key] = value
		if _, code := RecordCashReceipt(ctx, testdb.Offline(t, users, payRows(p)).DB, nil, "r", req); code != 409 {
			t.Fatal(key, code)
		}
	}
	for _, name := range []string{"create", "replay", "duplicate", "notify error", "transfer"} {
		t.Run(name, func(t *testing.T) {
			q := req
			row := cashPayment()
			steps := []bson.D{users, payRows(row)}
			kind := "payment-cash-received"
			switch name {
			case "create":
				steps = []bson.D{users, none}
			case "duplicate":
				steps = []bson.D{users, none, none, testdb.DuplicateKey(), payRows(row)}
			case "transfer":
				q.Method = new("bank-transfer")
				kind = "payment-transfer-received"
				row["provider"] = *q.Method
				a, b := maps.Clone(from), maps.Clone(to)
				a["workspaceGroupId"] = "g"
				b["workspaceGroupId"] = "g"
				steps = []bson.D{payRows(a, b), payRows(row)}
			}
			out := &receiptDelivery{}
			out.fail = name == "notify error"
			db := payHistoryDB(t, steps...)
			got, code := RecordCashReceipt(ctx, db.DB, out, "r", q)
			if out.fail && code != 503 || !out.fail && (code != 200 || got["item"].(bson.M)["note"] != "fee") {
				t.Fatal(got, code, len(db.Commands))
			}
			if len(out.intents) != 1 || out.key != kind+":cash:r:"+receiptRequest || out.intents[0].RecipientUserIDs[0] != "p" || (out.intents[0].Payload["workspaceGroupId"] == "g") != (name == "transfer") {
				t.Fatal(out)
			}
		})
	}
}

func TestCashReversal(t *testing.T) {
	p := cashPayment()
	id := paymentID(p)
	row, ok, fail := payRows(p), testdb.Written(1), testdb.Failure()
	for _, tc := range []struct {
		steps []bson.D
		want  int
	}{
		{[]bson.D{fail}, 503}, {[]bson.D{payRows(bson.M{})}, 404}, {[]bson.D{payRows(bson.M{"fulfillmentKind": "cash-receipt"})}, 404},
		{[]bson.D{payRows(bson.M{"fulfillmentKind": "cash-receipt", "recipientUserId": "r"})}, 409},
		{[]bson.D{row, fail}, 503}, {[]bson.D{row, ok, fail}, 503}, {[]bson.D{row, ok, ok, fail}, 503},
	} {
		if _, code := DeleteCashReceipt(t.Context(), testdb.Offline(t, tc.steps...).DB, "r", id); code != tc.want {
			t.Fatal(tc, code)
		}
	}
	db := payHistoryDB(t, row)
	got, code := DeleteCashReceipt(t.Context(), db.DB, "r", id)
	if code != 200 || got["item"].(bson.M)["status"] != "deleted" {
		t.Fatal(code, got)
	}
	for _, cmd := range db.Commands[2:4] {
		update := cmd.Lookup("updates", "0").Document()
		if update.Lookup("q", "cashReceiptReversals", "$ne").StringValue() != id || update.Lookup("u", "$addToSet", "cashReceiptReversals").StringValue() != id || update.Lookup("u", "$inc", "paymentAllTotals.EUR").Double() != -3 {
			t.Fatal(update)
		}
	}
}
