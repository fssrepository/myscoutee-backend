package mongo

import (
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
)

func TestModerationUpdateGuardsVersionAndPreservesTerminalStates(t *testing.T) {
	db := testdb.Offline(t, testdb.Written(2), testdb.Written(1), testdb.Failure())
	for i, status := range []string{"accepted", "blocked", "rejected"} {
		err := ApplyModeration(t.Context(), db.DB, "events", "sourceId", "e", 4, status)
		if (err != nil) != (i == 2) {
			t.Fatal(err)
		}
		update := db.Commands[i].Lookup("updates", "0").Document()
		set := update.Lookup("u", "0", "$set").Document()
		if !update.Lookup("multi").Boolean() || update.Lookup("q", "$or", "0", "moderationVersion", "$lte").AsInt64() != 4 || set.Lookup("moderationStatus", "$literal").StringValue() != status {
			t.Fatal(update)
		}
		if status == "accepted" {
			if set.Lookup("moderationPreviousStatus").StringValue() != "$$REMOVE" || set.Lookup("status", "$cond", "1", "$ifNull", "0").StringValue() != "$moderationPreviousStatus" {
				t.Fatal(set)
			}
		} else {
			protected := set.Lookup("status", "$cond", "0", "$in", "1").Array()
			if protected.Index(0).StringValue() != "DR" || protected.Index(1).StringValue() != "T" || protected.Index(2).StringValue() != "D" {
				t.Fatal(set)
			}
		}
	}
}
