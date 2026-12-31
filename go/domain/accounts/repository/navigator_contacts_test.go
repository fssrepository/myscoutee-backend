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

func TestNavigatorContactQueries(t *testing.T) {
	empty, fail := testdb.Rows("navigatorContacts"), testdb.Failure()
	saved := bson.M{"contacts": bson.A{bson.M{"id": "fallback", "userId": " u "}, bson.M{"id": " legacy "}, bson.M{}}}
	rows := testdb.Rows("navigatorContacts", saved)
	db := testdb.Offline(t, testdb.Rows("navigatorContacts", bson.M{"n": 1}), empty, fail, rows, empty, rows)
	if ok, err := SavedContacts(t.Context(), db.DB, "me", []string{"u"}); err != nil || !ok {
		t.Fatal(ok, err)
	}
	for i := range 3 {
		ids, err := SavedCandidateIDs(t.Context(), db.DB, "me")
		if (err != nil) != (i == 1) || i == 2 && (len(ids) != 2 || ids[0] != "u" || ids[1] != "legacy") {
			t.Fatal(ids, err)
		}
	}
	for _, want := range []int{0, 3} {
		got, err := Contacts(t.Context(), db.DB, "me")
		if err != nil || len(got) != want || got == nil {
			t.Fatal(got, err)
		}
	}
}

func TestContactWrites(t *testing.T) {
	fail, w := testdb.Failure(), testdb.Written(1)
	db := testdb.Offline(t, bson.D{{Key: "ok", Value: 1}, {Key: "value", Value: nil}}, fail, w, fail, w, w)
	if got, err := UpdateContacts(t.Context(), db.DB, "me", nil, "gone", "now"); got == nil || len(got) != 0 || err != nil {
		t.Fatal(got, err)
	}
	if _, err := UpdateContacts(t.Context(), db.DB, "me", nil, "", "now"); err == nil || !db.Commands[1].Lookup("upsert").Boolean() {
		t.Fatal(err)
	}
	if err := SetContactCount(t.Context(), db.DB, "me", 3); err != nil || db.Commands[2].Lookup("updates", "0", "u", "0", "$set", "activities", "$mergeObjects", "1", "contacts").AsInt64() != 3 {
		t.Fatal(err)
	}
	if err := EnsureContactIndexes(t.Context(), db.DB); err == nil {
		t.Fatal("missing error")
	}
	if err := EnsureContactIndexes(t.Context(), db.DB); err != nil || !db.Commands[4].Lookup("indexes", "0", "sparse").Boolean() || !db.Commands[5].Lookup("indexes", "0", "unique").Boolean() {
		t.Fatal(err)
	}
}
