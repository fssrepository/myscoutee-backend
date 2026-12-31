package service

import (
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"testing"
)

func TestHistoryPagination(t *testing.T) {
	ctx := t.Context()
	meta := payRows(bson.M{"count": bson.A{bson.M{"total": 2}}, "page": bson.A{bson.M{"ids": bson.A{"p"}}}})
	none, fail := payRows(), testdb.Failure()
	if _, code := PaymentHistory(ctx, nil, "u", "", "invalid", "", 0, 10); code != 400 {
		t.Fatal(code)
	}
	if _, code := PaymentHistory(ctx, testdb.Offline(t, none).DB, "u", "m", "", "", 0, 10); code != 404 {
		t.Fatal(code)
	}
	if got := historyFilter("u", "income", "u"); got["userId"] != "u" || got["$or"] != nil {
		t.Fatal(got)
	}
	for _, steps := range [][]bson.D{{fail}, {none}, {payRows(bson.M{"count": "invalid"})}, {meta, fail}, {meta, none, fail}, {meta, none, none, fail}} {
		if _, code := PaymentHistory(ctx, testdb.Offline(t, steps...).DB, "u", "", "", "", 0, 10); code != 503 {
			t.Fatal(code)
		}
	}
	for _, empty := range []bson.M{{}, {"page": bson.A{bson.M{}}}} {
		if got, code := PaymentHistory(ctx, payHistoryDB(t, payRows(empty)).DB, "u", "", "expenses", "", 0, 50); code != 200 || got["nextCursor"] != nil {
			t.Fatal(got, code)
		}
	}
	totals := payRows(bson.M{"paymentSpentTotals": bson.M{"eur": 1.0, "USD": 0, "bad!": 4}, "paymentIncomeTotals": bson.M{"HUF": 10}})
	db := payHistoryDB(t, payRows(bson.M{"_id": "m"}), meta, payRows(bson.M{"_id": "p", "userId": "u"}), none, totals)
	got, code := PaymentHistory(ctx, db.DB, "u", "m", "", "", 0, 1)
	if code != 200 || got["nextCursor"] != "1" || got["total"] != int64(2) || len(got["spendingTotals"].(bson.M)) != 1 || got["spendingTotals"].(bson.M)["EUR"] != 1.0 || got["incomeTotals"].(bson.M)["HUF"] != 10.0 {
		t.Fatal(got, code)
	}
	if db.Commands[1].Lookup("pipeline", "0", "$match", "paymentMethodId").StringValue() != "m" {
		t.Fatal(db.Commands[1])
	}
}

func TestHistoryEnrichment(t *testing.T) {
	ctx := t.Context()
	rows := []bson.M{
		{"_id": "a", "userId": "u", "recipientUserId": "v", "paymentMethodId": "m", "fulfillmentKind": "client", "sourceId": "asset"},
		{"_id": "b", "userId": "v", "paymentMethodId": "m"},
		{"_id": "c", "paymentMethodId": "m"},
		{"_id": "d", "auditKind": "refund", "refundRequestStatus": "pending"},
	}
	fail, none := testdb.Failure(), payRows()
	for _, steps := range [][]bson.D{{fail}, {none, fail}, {none, none, fail}} {
		if _, code := historyResponse(ctx, testdb.Offline(t, steps...).DB, "u", rows); code != 503 {
			t.Fatal(code)
		}
	}
	db := testdb.Offline(t, payRows(bson.M{"userId": "v", "name": "V"}), none, payRows(bson.M{"_id": "m", "userId": "u"}))
	got, err := historyItems(ctx, db.DB, "u", rows)
	if err != nil || len(got) != 4 || *got[0]["counterpartyName"].(*string) != "V" || got[0]["contextAssetId"] != "asset" || got[0]["paymentMethod"] == nil || got[1]["paymentMethod"] != nil || got[2]["paymentMethod"] != nil {
		t.Fatal(got, err)
	}
	if _, err := historyItems(ctx, testdb.Offline(t, none).DB, "u", []bson.M{{"cancellationPolicy": func() {}}}); err == nil {
		t.Fatal("expected invalid policy")
	}
	if result, code := historyMutation(ctx, payHistoryDB(t).DB, "u", bson.M{"auditKind": "refund"}); code != 200 || len(result["items"].([]bson.M)) != 1 {
		t.Fatal(result, code)
	}
	refund := bson.M{"auditKind": "refund", "supersedesPaymentId": "p"}
	for _, steps := range [][]bson.D{{fail}, {none, fail}} {
		if _, code := historyMutation(ctx, testdb.Offline(t, steps...).DB, "u", refund); code != 503 {
			t.Fatal(code)
		}
	}
	for _, p := range []bson.D{none, payRows(bson.M{"userId": "other"})} {
		if result, code := historyMutation(ctx, payHistoryDB(t, p).DB, "u", refund); code != 200 || len(result["items"].([]bson.M)) != 1 {
			t.Fatal(result, code)
		}
	}
}
