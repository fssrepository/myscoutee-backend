package service

import (
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestTasksPageSharesMembershipsWithoutGrantingAdminAccess(t *testing.T) {
	db := testdb.Offline(t,
		testdb.Rows("activityMembers", bson.M{"ownerId": "managed", "role": "Admin"}, bson.M{"ownerId": "joined", "role": "Member"}, bson.M{"ownerId": "deleted", "role": "Admin"}),
		testdb.Rows("communityGroups", bson.M{"_id": "managed", "name": "Admin group"}, bson.M{"_id": "joined", "name": "Member group"}),
		testdb.Rows(scheduled, bson.M{"_id": "one", "communityId": "managed", "audienceAll": true}, bson.M{"_id": "two", "communityId": "joined", "audienceAll": true}),
		testdb.Rows("activityMembers", bson.M{"ownerId": "joined", "userId": "me"}),
		testdb.Rows("users", bson.M{"menuCounters": bson.M{"communityTask_active": 5}}))
	out, status := TasksPage(t.Context(), db.DB, "me", "active", "1", 2)
	if status != 200 || len(db.Commands) != 5 || out["total"] != 5 || out["nextCursor"] != "2" {
		t.Fatal(status, out, db.Commands)
	}
	cmd := db.Commands[2]
	ids := cmd.Lookup("filter", "$or", "1", "communityId", "$in").Array()
	values, _ := ids.Values()
	if ids.Index(0).StringValue() != "managed" || len(values) != 1 || cmd.Lookup("skip").AsInt64() != 2 || cmd.Lookup("sort", "nextDueAtIso").AsInt64() != 1 {
		t.Fatal(cmd)
	}
	rows := out["items"].([]bson.M)
	if rows[0]["canManage"] != true || rows[1]["canManage"] != false || rows[1]["communityName"] != "Member group" || rows[1]["affectedCount"] != 1 {
		t.Fatal(rows)
	}
}

func TestCaseCalendarKeepsOverlappingTasksAndSeparateRange(t *testing.T) {
	start, end := "2026-03-01", "2026-03-02"
	f, _, _, ok := (CaseQuery{RangeStart: &start, RangeEnd: &end}).filter()
	if !ok {
		t.Fatal(f)
	}
	match := f["boardTasks"].(bson.M)["$elemMatch"].(bson.M)
	if match["startAtIso"].(bson.M)["$lt"] != "2026-03-03T00:00:00Z" || match["$or"].(bson.A)[0].(bson.M)["endAtIso"].(bson.M)["$gt"] != "2026-03-01T00:00:00Z" {
		t.Fatal(match)
	}
}
