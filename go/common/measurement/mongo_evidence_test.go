package measurement

import (
	"slices"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestEvidenceSortAndAttendanceProjection(t *testing.T) {
	rows := []Evidence{{User: "a", At: "1", Action: "b", Source: "1"}, {User: "a", At: "1", Action: "b", Source: "2"}, {User: "a", At: "1", Action: "c"}, {User: "a", At: "2"}, {User: "b"}}
	for i, a := range rows {
		for j, b := range rows {
			if a.Before(b) != (i < j) {
				t.Fatal(i, j)
			}
		}
	}
	for _, action := range []string{"verified-attendance", "invitation"} {
		db := testdb.Offline(t, testdb.Rows("events"))
		cursor, err := (Source{Collection: "events", Action: action, User: "$viewer", Filter: bson.M{"active": true}}).Open(t.Context(), db.DB)
		if err != nil {
			t.Fatal(err)
		}
		if err = cursor.Close(t.Context()); err != nil {
			t.Fatal(err)
		}
		cmd := db.Commands[0]
		if !cmd.Lookup("pipeline", "0", "$match", "active").Boolean() || cmd.Lookup("pipeline", "1", "$project", "eventId").IsZero() != (action != "verified-attendance") || cmd.Lookup("cursor", "batchSize").AsInt64() != BatchSize {
			t.Fatal(cmd)
		}
		fields, _ := cmd.Lookup("pipeline", "2", "$sort").Document().Elements()
		var keys []string
		for _, e := range fields {
			keys = append(keys, e.Key())
		}
		if !slices.Equal(keys, []string{"userId", "occurredAt", "actionType", "sourceId"}) {
			t.Fatal(keys)
		}
	}
}
