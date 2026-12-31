package measurement

import (
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/common/measurement"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestEligible(t *testing.T) {
	if got, err := Eligible(t.Context(), nil, []measurement.Evidence{{}}); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
	batch := []measurement.Evidence{{User: "a"}, {User: "a"}, {User: "b"}}
	db := testdb.Offline(t, testdb.Failure(), testdb.Rows("users", bson.M{"userId": "a"}, bson.M{"userId": 1}))
	if _, err := Eligible(t.Context(), db.DB, batch); err == nil {
		t.Fatal("lookup")
	}
	got, err := Eligible(t.Context(), db.DB, batch)
	if err != nil || len(got) != 1 || !got["a"] {
		t.Fatal(got, err)
	}
	filter := db.Commands[1].Lookup("filter").Document()
	ids, err := filter.Lookup("userId", "$in").Array().Values()
	if err != nil || len(ids) != 2 || ids[1].StringValue() != "b" || !filter.Lookup("networkMeasurementExcluded", "$ne").Boolean() || filter.Lookup("hostTier", "$not").Type != bson.TypeRegex {
		t.Fatal(filter, err)
	}
}
