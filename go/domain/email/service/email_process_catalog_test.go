package service

import (
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestDeliveryPrivacy(t *testing.T) {
	w := testdb.Written(1)
	for _, anonymize := range []bool{false, true} {
		action := PurgeDeliveryData
		if anonymize {
			action = AnonymizeAuthors
		}
		for i := 0; i <= 4; i++ {
			steps := []bson.D{w, w, w, w}
			if i < 4 {
				steps[i] = testdb.Failure()
			}
			db := testdb.Offline(t, steps...)
			err := action(t.Context(), db.DB, "u")
			if (err == nil) != (i == 4) || len(db.Commands) != min(i+1, 4) {
				t.Fatal(i, err, len(db.Commands))
			}
			if anonymize {
				if db.Commands[0].Lookup("updates", "0", "u", "$set", "createdUser").StringValue() != "deleted-user" {
					t.Fatal(db.Commands)
				}
			} else if i == 4 && db.Commands[3].Lookup("delete").StringValue() != "emailOutbox" {
				t.Fatal(db.Commands)
			}
		}
	}
}

func TestMessageCatalog(t *testing.T) {
	db := testdb.Offline(t, testdb.Rows("emailTemplates", bson.M{"templateKey": "a"}), testdb.Rows(messageTasks, bson.M{"taskKey": "first", "status": "scheduled", "dueAtIso": "soon"}, bson.M{"status": "completed", "dueAtIso": "past"}), testdb.Failure())
	got, err := EnabledTemplates(t.Context(), db.DB, new("group"))
	if err != nil || len(got) != 1 || got[0]["templateKey"] != "a" || !db.Commands[0].Lookup("filter", "enabled").Boolean() {
		t.Fatal(got, err)
	}
	rows, err := RecentTaskResults(t.Context(), db.DB, nil)
	if err != nil || len(rows) != 2 || rows[0]["nextDueAtIso"] != "soon" || rows[1]["nextDueAtIso"] != "" || db.Commands[1].Lookup("limit").AsInt64() != 12 {
		t.Fatal(rows, err)
	}
	if _, err := RecentTaskResults(t.Context(), db.DB, nil); err == nil {
		t.Fatal("query failure")
	}
}
