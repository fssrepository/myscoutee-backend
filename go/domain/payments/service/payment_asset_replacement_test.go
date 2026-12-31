package service

import (
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"testing"
)

func TestPaymentReplacementValidation(t *testing.T) {
	for _, tc := range []struct {
		prior, next, from, to, id string
		want                      int
	}{
		{"", "", "", "", "", 200}, {"", "s", "", "", "", 409}, {"p", "", "", "", "", 400}, {"p", "s", "", "", "", 400},
		{"p", "s", "a", "", "", 400}, {"p", "s", "a", "a", "", 400}, {"p", "s", "a", "b", "", 400},
	} {
		if _, code := ValidateAssetPaymentReplacement(t.Context(), nil, tc.prior, tc.next, tc.from, tc.to, tc.id, "", ""); code != tc.want {
			t.Fatal(tc, code)
		}
	}
	old := bson.M{"_id": "p", "userId": "from", "sourceId": "a", "amount": 2.0}
	next := bson.M{"_id": "s", "userId": "to", "sourceId": "a", "amount": 2.0, "status": "authorized"}
	fail, none := testdb.Failure(), payRows()
	for _, tc := range []struct {
		steps []bson.D
		want  int
	}{
		{[]bson.D{fail}, 503}, {[]bson.D{payRows(old), fail}, 503}, {[]bson.D{none, none, none, none, payRows(next)}, 404},
		{[]bson.D{payRows(old), none, none, none, none}, 404}, {[]bson.D{payRows(old), payRows(next)}, 200},
	} {
		pair, code := ValidateAssetPaymentReplacement(t.Context(), testdb.Offline(t, tc.steps...).DB, "p", "s", "from", "to", "a", "", "")
		if code != tc.want || code == 200 && (pair.Predecessor != "p" || pair.Successor != "s") {
			t.Fatal(pair, code)
		}
	}
	for _, tc := range []struct {
		onOld bool
		key   string
		value any
	}{
		{true, "userId", "wrong"}, {false, "userId", "wrong"}, {true, "sourceId", "wrong"}, {false, "sourceId", "wrong"},
		{true, "contextEventId", "other"}, {false, "contextSubEventId", "other"}, {false, "status", "failed"}, {false, "bookingStatus", "cancelled"}, {false, "refundStatus", "full"},
		{false, "currency", "EUR"}, {false, "amount", 3.0}, {false, "predecessorPaymentId", "other"}, {true, "successorPaymentId", "other"},
	} {
		row := next
		if tc.onOld {
			row = old
		}
		prior, exists := row[tc.key]
		row[tc.key] = tc.value
		_, code := ValidateAssetPaymentReplacement(t.Context(), testdb.Offline(t, payRows(old), payRows(next)).DB, "p", "s", "from", "to", "a", "e", "s")
		if code != 409 {
			t.Fatal(tc, code)
		}
		if exists {
			row[tc.key] = prior
		} else {
			delete(row, tc.key)
		}
	}
	old["successorPaymentId"] = "s"
	next["predecessorPaymentId"] = "p"
	old["contextEventId"] = "e"
	next["contextEventId"] = "e"
	if _, code := ValidateAssetPaymentReplacement(t.Context(), testdb.Offline(t, payRows(old), payRows(next)).DB, "p", "s", "from", "to", "a", "e", "s"); code != 200 {
		t.Fatal(code)
	}
}

func TestPaymentReplacementCompletion(t *testing.T) {
	ctx := t.Context()
	if code := (AssetPaymentReplacement{}).Complete(ctx, nil, true, "", "", ""); code != 200 {
		t.Fatal(code)
	}
	pair := AssetPaymentReplacement{"p", "s"}
	fail, none, ok := testdb.Failure(), payRows(), testdb.Written(1)
	old := payRows(bson.M{"_id": "p", "refundStatus": "full"})
	next := payRows(bson.M{"_id": "s", "userId": "to"})
	linked := payRows(bson.M{"_id": "s", "userId": "to", "predecessorPaymentId": "p"})
	for _, tc := range []struct {
		name  string
		steps []bson.D
		want  int
	}{
		{"old", []bson.D{fail}, 503}, {"new", []bson.D{old, fail}, 503}, {"actor", []bson.D{old, old}, 409},
		{"wrong predecessor", []bson.D{old, payRows(bson.M{"userId": "to", "predecessorPaymentId": "other"})}, 409},
		{"wrong successor", []bson.D{payRows(bson.M{"successorPaymentId": "other"}), linked}, 409},
		{"new profile", []bson.D{old, next, fail}, 503}, {"write new", []bson.D{old, next, none, testdb.Written(0)}, 409},
		{"old profile", []bson.D{old, linked, fail}, 503}, {"write old", []bson.D{old, linked, none, testdb.Written(0)}, 409},
		{"refund", []bson.D{payRows(bson.M{"_id": "p", "successorPaymentId": "s"}), linked, fail}, 503},
		{"link", []bson.D{old, next, none, ok, none, ok}, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			if code := pair.Complete(ctx, db.DB, true, "to", "e", "stage"); code != tc.want {
				t.Fatal(code, len(db.Commands))
			}
			if tc.name == "link" {
				a, b := db.Commands[3].Lookup("updates", "0", "u").Document(), db.Commands[5].Lookup("updates", "0", "u").Document()
				if a.Lookup("predecessorPaymentId").StringValue() != "p" || b.Lookup("successorPaymentId").StringValue() != "s" || a.Lookup("contextSubEventId").StringValue() != "stage" {
					t.Fatal(a, b)
				}
			}
		})
	}
}
