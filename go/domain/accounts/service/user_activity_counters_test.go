package service

import (
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestRefreshEventCountersBatchesProfilesAndWatchesByAccount(t *testing.T) {
	profile := bson.M{"userId": "profile", "accountUserId": "account"}
	watch := bson.M{"userId": "account", "eventId": "e"}
	db := testdb.Offline(t, testdb.Rows("users", profile), testdb.Rows("users", profile, bson.M{"userId": "other", "accountUserId": "account"}),
		testdb.Rows("eventWatchSubscriptions", watch, watch, bson.M{"userId": "profile", "eventId": ""}),
		testdb.Rows("events"), testdb.Rows("activityMembers"), testdb.Rows("eventTickets"), testdb.Written(1),
		testdb.Rows("events"), testdb.Rows("activityMembers"), testdb.Rows("eventTickets"), testdb.Written(1))
	if err := RefreshEventCounters(t.Context(), db.DB, []string{"profile", "profile"}); err != nil || len(db.Commands) != 11 {
		t.Fatal(err, db.Commands)
	}
	for i, user := range []string{"profile", "account"} {
		tickets, update := db.Commands[5+i*4], db.Commands[6+i*4]
		ids, _ := tickets.Lookup("filter", "holderUserId", "$in").Array().Values()
		if len(ids) != 1+i*2 || ids[0].StringValue() != user {
			t.Fatal(tickets)
		}
		if update.Lookup("updates", "0", "q", "userId").StringValue() != user || update.Lookup("updates", "0", "u", "$set", "activities.event.watchlist").AsInt64() != int64(i) {
			t.Fatal(update)
		}
	}
}
