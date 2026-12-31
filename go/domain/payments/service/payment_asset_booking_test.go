package service

import (
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"testing"
)

func TestPrepareAssetPayments(t *testing.T) {
	req := func(user, session string, n int32, amount float64) bson.M {
		return bson.M{"userId": user, "booking": bson.M{"paymentSessionId": session, "quantity": n, "totalAmount": amount}}
	}
	prev := req("u", "s", 1, 2)
	next := req("u", "new", 1, 2)
	fail, none := testdb.Failure(), payRows()
	missing := []bson.D{none, none, none, none}
	payment := payRows(bson.M{"userId": "u", "sourceId": "a"})
	var first AssetPayments
	if code := first.Prepare(t.Context(), testdb.Offline(t, payment).DB, "a", nil, next, nil, "new"); code != 200 || len(first) != 1 || first[0].cancel || first[0].previous != nil {
		t.Fatal(code, first)
	}
	for _, tc := range []struct {
		name          string
		next          bson.M
		steps         []bson.D
		status, count int
	}{
		{"absent", bson.M{}, nil, 200, 0}, {"same", prev, nil, 200, 0}, {"read old", nil, []bson.D{fail}, 503, 0},
		{"missing old", nil, missing, 403, 0}, {"cancel", nil, []bson.D{payment}, 200, 1},
		{"read new", next, []bson.D{payment, fail}, 503, 1}, {"missing new", next, append([]bson.D{payment}, missing...), 403, 1},
		{"swap", next, []bson.D{payment, payment}, 200, 2}, {"quantity", req("u", "s", 2, 2), []bson.D{payment}, 200, 1},
		{"price", req("u", "s", 1, 3), []bson.D{payment}, 200, 1}, {"payer", req("other", "s", 1, 2), []bson.D{payment}, 403, 0},
	} {
		var changes AssetPayments
		code := changes.Prepare(t.Context(), testdb.Offline(t, tc.steps...).DB, "a", prev, tc.next, "old", "new")
		if code != tc.status || len(changes) != tc.count || tc.count == 2 && (!changes[0].cancel || changes[1].cancel || changes[0].policy != "old" || changes[1].policy != "new") {
			t.Fatal(tc.name, code, changes)
		}
	}
}

func TestApplyAssetPayments(t *testing.T) {
	none, fail, ok := payRows(), testdb.Failure(), testdb.Written(1)
	for _, tc := range []struct {
		name, kind, state, fulfillment string
		cancel                         bool
		steps                          []bson.D
		want                           int
	}{
		{"profile", "", "", "", false, []bson.D{fail}, 503}, {"cancel failure", "", "released", "", true, []bson.D{none, fail}, 503},
		{"cancel", "", "released", "", true, []bson.D{none, ok}, 200}, {"record failure", "", "", "", false, []bson.D{none, fail}, 503},
		{"join", "client", "authorized", "", false, []bson.D{none, ok}, 200}, {"paid", "client", "captured", "succeeded", false, []bson.D{none, ok}, 200},
		{"pending", "client", "pending", "", false, []bson.D{none, ok}, 200},
	} {
		p := bson.M{"_id": "p", "status": tc.state, "fulfillmentKind": tc.kind, "fulfillmentStatus": tc.fulfillment}
		db := testdb.Offline(t, tc.steps...)
		changes := AssetPayments{{payment: p, booking: bson.M{"eventId": "e", "subEventId": "s"}, cancel: tc.cancel}}
		if code := changes.Apply(t.Context(), db.DB, "title", true); code != tc.want {
			t.Fatal(tc, code)
		}
		if tc.want == 200 && !tc.cancel && (p["bookingStatus"] != "joined" || (p["fulfillmentStatus"] == "succeeded") != (tc.state != "pending")) {
			t.Fatal(tc, p)
		}
	}
}

func TestAssetRevisionAmounts(t *testing.T) {
	none, ok := payRows(), testdb.Written(1)
	for _, tc := range []struct {
		name      string
		old, next bson.M
		delta     float64
		write     bool
	}{
		{"unchanged", bson.M{}, bson.M{"totalAmount": 4.0}, 0, false},
		{"quantity only", bson.M{"quantity": 1, "totalAmount": 3.0}, bson.M{"quantity": 2, "totalAmount": 3.0}, 0, true},
		{"takeover", bson.M{}, bson.M{"previousTotalAmount": 1.25, "totalAmount": 3.0}, 1.75, true},
	} {
		c := assetPaymentChange{payment: bson.M{"_id": "p", "amount": 4.0}, previous: tc.old, booking: tc.next}
		changes := AssetPayments{c}
		if code := changes.Apply(t.Context(), testdb.Offline(t, testdb.Failure()).DB, "title", true); code != 503 {
			t.Fatal(code)
		}
		db := testdb.Offline(t, none, ok)
		code := changes.Apply(t.Context(), db.DB, "title", true)
		if code != 200 || (len(db.Commands) == 2) != tc.write {
			t.Fatal(tc, code, len(db.Commands))
		}
		if tc.write {
			doc := db.Commands[1].Lookup("documents", "0").Document()
			if doc.Lookup("adjustmentAmount").Double() != tc.delta || doc.Lookup("supersedesPaymentId").StringValue() != "p" {
				t.Fatal(doc)
			}
		}
	}
}
