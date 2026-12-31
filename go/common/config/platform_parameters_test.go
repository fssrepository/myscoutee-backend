package config

import (
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestNotificationParametersPreferActiveVersionAndPreserveScope(t *testing.T) {
	const collection = "affinityConfigs"
	empty := testdb.Rows(collection)
	row := testdb.Rows(collection, bson.M{"notifications": bson.M{"key": "value"}})
	db := testdb.Offline(t, row, empty, row, empty, empty, testdb.Failure())
	for _, group := range []*string{nil, new("work")} {
		if v, err := NotificationParameters(t.Context(), db.DB, group); err != nil || v["key"] != "value" {
			t.Fatal(v, err)
		}
	}
	if db.Commands[0].Lookup("filter", "key").StringValue() != "default" || !db.Commands[1].Lookup("filter", "active").Boolean() || !db.Commands[2].Lookup("filter", "active").IsZero() || db.Commands[2].Lookup("filter", "key").StringValue() != "work" || db.Commands[2].Lookup("sort", "version").AsInt64() != -1 {
		t.Fatal(db.Commands)
	}
	if v, err := NotificationParameters(t.Context(), db.DB, nil); err != nil || v != nil {
		t.Fatal(v, err)
	}
	if v, err := NotificationParameters(t.Context(), db.DB, nil); err == nil || v != nil {
		t.Fatal(v, err)
	}
}
