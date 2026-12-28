package service

import (
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestGroupRosterHidesBothBlockDirections(t *testing.T) {
	admin := bson.M{"userId": "admin", "status": "accepted", "role": "Admin"}
	db := testdb.Offline(t, testdb.Rows("communityGroups", bson.M{"_id": "group"}), testdb.Rows("activityMembers", admin),
		testdb.Rows("activityMembers", admin, bson.M{"userId": "in", "status": "accepted"}, bson.M{"userId": "out", "status": "accepted"}, bson.M{"userId": "other", "status": "accepted"}),
		testdb.Rows("users", bson.M{"userId": "admin"}, bson.M{"userId": "in", "blockedUserIds": bson.A{"admin"}}, bson.M{"userId": "out"}, bson.M{"userId": "other"}))
	rows, code := Roster(t.Context(), db.DB, bson.M{"userId": "admin", "blockedUserIds": bson.A{"out"}}, "group", false)
	if code != 200 || len(rows) != 2 || rows[0]["userId"] != "admin" || rows[1]["userId"] != "other" {
		t.Fatal(code, rows)
	}
}
