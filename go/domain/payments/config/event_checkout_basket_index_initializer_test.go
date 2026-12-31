package config

import (
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
)

func TestEnsureBasketIndexesLimitsUniquenessToActiveReservations(t *testing.T) {
	db := testdb.Offline(t, testdb.Written(1), testdb.Failure())
	if err := EnsureBasketIndexes(t.Context(), db.DB); err != nil {
		t.Fatal(err)
	}
	cmd := db.Commands[0]
	indexes, err := cmd.Lookup("indexes").Array().Values()
	if err != nil || len(indexes) != 5 || cmd.Lookup("createIndexes").StringValue() != "eventCheckoutBasketItems" {
		t.Fatal(cmd, err)
	}
	byName := map[string]bson.Raw{}
	for _, index := range indexes {
		doc := index.Document()
		byName[doc.Lookup("name").StringValue()] = doc
	}
	item := byName["checkout_basket_item_id"]
	active := byName["checkout_basket_active_user_source_item"]
	if item == nil || active == nil || !item.Lookup("sparse").Boolean() || item.Lookup("key", "itemId").Int32() != 1 ||
		!active.Lookup("unique").Boolean() || !active.Lookup("partialFilterExpression", "reservationActive").Boolean() {
		t.Fatal(item, active)
	}
	for _, field := range []string{"userId", "sourceId", "itemId"} {
		if active.Lookup("key", field).Int32() != 1 {
			t.Fatal(active)
		}
	}
	if err := EnsureBasketIndexes(t.Context(), db.DB); err == nil {
		t.Fatal("ignored index creation failure")
	}
}
