package repository

import (
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestDeleteContactOnlyUpdatesTheOwnersAddressBook(t *testing.T) {
	after := bson.D{{Key: "ok", Value: 1}, {Key: "value", Value: bson.M{"contacts": bson.A{}}}}
	db := testdb.Offline(t, after)
	contacts, err := UpdateContacts(t.Context(), db.DB, "owner", nil, "entry", "2026-12-28T01:00:00Z")
	if err != nil || len(contacts) != 0 || len(db.Commands) != 1 {
		t.Fatalf("delete: %v, %v, %v", contacts, err, db.Commands)
	}
	remove := db.Commands[0]
	if remove.Lookup("query", "userId").StringValue() != "owner" ||
		remove.Lookup("update", "$pull", "contacts", "id").StringValue() != "entry" {
		t.Fatalf("unexpected writes: %v", db.Commands)
	}
}
