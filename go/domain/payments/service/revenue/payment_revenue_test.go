package revenue

import (
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"testing"
)

func TestCandidates(t *testing.T) {
	for _, reply := range []bson.D{testdb.Failure(), testdb.Rows("payments", bson.M{"amount": "bad"})} {
		if err := Candidates(t.Context(), testdb.Offline(t, reply).DB, true, func(Payment) { t.Fatal("unexpected candidate") }); err == nil {
			t.Fatal("missing error")
		}
	}
	for _, daily := range []bool{false, true} {
		db := testdb.Offline(t, testdb.Rows("payments", bson.M{"provider": " DUMMY "}, bson.M{"gatewaySessionId": " Dummy_a "}, bson.M{"checkoutSessionId": "dummy_b"}, bson.M{"amount": 3.5, "provider": "real"}))
		var got []Payment
		err := Candidates(t.Context(), db.DB, daily, func(p Payment) { got = append(got, p) })
		if err != nil || len(got) != 1 || got[0].Amount != 3.5 {
			t.Fatal(got, err)
		}
		for _, key := range []string{"userId", "sourceId"} {
			if (db.Commands[0].Lookup("projection", key).Type == 0) != daily {
				t.Fatal(db.Commands)
			}
		}
	}
}
