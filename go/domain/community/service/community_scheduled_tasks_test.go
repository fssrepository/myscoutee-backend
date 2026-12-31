package service

import (
	"testing"

	groups "github.com/fssrepository/myscoutee-backend/go/domain/groups/api"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

const taskStart = "2024-01-31T12:30:00.000Z"

func personalTask() bson.M {
	return bson.M{"_id": "t", "ownerAccountId": "owner", "audienceAccountIds": bson.A{"owner"}, "version": int64(1), "startAtIso": taskStart, "nextDueAtIso": taskStart, "frequency": "monthly", "enabled": true, "caseType": "fault"}
}

func TestTasksPage(t *testing.T) {
	none, fail := communityRows(), testdb.Failure()
	batch := communityRows(personalTask(), bson.M{"communityId": "g", "deleted": true, "audienceAll": true}, bson.M{"communityId": "g", "audienceAccountIds": bson.A{"owner", "outsider"}})
	for _, tc := range []struct {
		status, cursor string
		steps          []bson.D
		want           int
	}{
		{"other", "", nil, 400}, {"active", "bad", nil, 400}, {"paused", "", []bson.D{fail}, 503},
		{"trash", "", []bson.D{none, fail}, 503}, {"trash", "", []bson.D{none, batch, fail}, 503},
		{"active", "", []bson.D{none, none, fail}, 503}, {"paused", "", []bson.D{none, none, none}, 200},
	} {
		got, s := TasksPage(t.Context(), testdb.Offline(t, tc.steps...).DB, "owner", tc.status, tc.cursor, 5)
		if s != tc.want || got["nextCursor"] != nil {
			t.Fatal(tc, s, got)
		}
	}
	members := communityRows(bson.M{"ownerId": "g", "role": "Admin", "userId": "owner"}, bson.M{"ownerId": "g", "userId": "other"})
	counters := communityRows(bson.M{"menuCounters": bson.M{"communityTask_active": 7, "communityTask_paused": 1, "communityTask_trash": 4}})
	db := testdb.Offline(t, members, communityGroup(), batch, members, counters)
	got, s := TasksPage(t.Context(), db.DB, "owner", "active", "1", 3)
	if s != 200 || got["nextCursor"] != "2" || got["total"] != 7 || got["context"].(map[string]int)["total"] != 8 || db.Commands[2].Lookup("skip").AsInt64() != 3 {
		t.Fatal(got, s)
	}
	for i, item := range got["items"].([]bson.M) {
		if item["canManage"] != true || item["affectedCount"] != []int{1, 2, 1}[i] || item["status"] != []string{"active", "trash", "paused"}[i] {
			t.Fatal(item)
		}
	}
}

func TestTaskActions(t *testing.T) {
	for _, tc := range []struct {
		action           string
		enabled, deleted bool
		want             int
		status           string
	}{
		{"trash", true, false, 200, "trash"}, {"pause", true, false, 200, "paused"}, {"resume", false, false, 200, "active"}, {"restore", false, true, 200, "active"},
		{"pause", false, false, 409, ""}, {"resume", true, false, 409, ""}, {"trash", false, true, 409, ""},
	} {
		row := personalTask()
		row["enabled"], row["deleted"] = tc.enabled, tc.deleted
		got, s := TaskAction(t.Context(), communityDB(t, communityRows(row)).DB, "owner", "t", tc.action)
		if s != tc.want || s == 200 && (got["status"] != tc.status || got["version"] != int64(2)) {
			t.Fatal(tc, got, s)
		}
	}
	for _, tc := range []struct {
		reply bson.D
		want  int
	}{{testdb.Failure(), 503}, {communityRows(), 404}, {communityRows(personalTask()), 403}} {
		if _, s := TaskAction(t.Context(), testdb.Offline(t, tc.reply).DB, "other", "t", "trash"); s != tc.want {
			t.Fatal(s)
		}
	}
}

func TestSaveScheduledTasks(t *testing.T) {
	for _, tc := range []struct {
		name string
		want int
	}{
		{"bad date", 400}, {"bad title", 400}, {"frequency", 400}, {"personal", 200}, {"save failed", 503}, {"deleted", 409}, {"version", 409}, {"edit", 200}, {"change", 200},
		{"group failure", 503}, {"inactive", 404}, {"base", 404}, {"member", 403}, {"invalid", 400}, {"empty", 400}, {"selected", 200}, {"everyone", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := SaveTaskRequest{StartAtIso: taskStart, Frequency: "monthly", SaveCaseRequest: SaveCaseRequest{Title: " Title ", Description: new("Note"), CaseType: "fault"}}
			actor := "owner"
			var steps []bson.D
			switch tc.name {
			case "bad date":
				q.StartAtIso = ""
			case "bad title":
				q.Title = ""
			case "frequency":
				q.Frequency = "other"
			case "personal":
				q.CommunityID = "  "
			case "save failed":
				steps = []bson.D{testdb.Failure()}
			case "deleted", "version", "edit", "change":
				row := personalTask()
				row["deleted"] = tc.name == "deleted"
				row["nextDueAtIso"] = "2024-02-29T12:30:00.000Z"
				q.ID, q.Version = new("t"), new(int64(1))
				if tc.name == "version" {
					q.Version = nil
				}
				if tc.name == "change" {
					q.Frequency = "once"
				}
				steps = []bson.D{communityRows(row)}
			default:
				q.CommunityID = "g"
				steps = []bson.D{communityGroup(), communityMembers()}
				switch tc.name {
				case "group failure":
					steps[0] = testdb.Failure()
				case "inactive":
					steps[0] = communityRows()
				case "base":
					q.CommunityID = groups.BaseIDs[1]
				case "member":
					actor = "member"
				case "invalid":
					q.AudienceAccountIDs = []string{"other"}
				case "empty":
					q.AudienceAccountIDs = []string{}
				case "selected":
					q.AudienceAccountIDs = []string{"member"}
				case "everyone":
					q.AudienceAll = true
				}
			}
			got, s := SaveTask(t.Context(), communityDB(t, steps...).DB, actor, q)
			if s != tc.want {
				t.Fatal(got, s)
			}
			if s == 200 {
				want := taskStart
				if tc.name == "edit" {
					want = "2024-02-29T12:30:00.000Z"
				}
				count := 1
				if q.AudienceAll {
					count = 2
				}
				if got["title"] != "Title" || got["nextDueAtIso"] != want || got["affectedCount"] != count || got["canManage"] != true {
					t.Fatal(got)
				}
			}
		})
	}
}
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

func TestGroupTaskAction(t *testing.T) {
	row := personalTask()
	row["communityId"] = "g"
	db := communityDB(t, communityRows(row), communityGroup(), communityMembers())
	got, status := TaskAction(t.Context(), db.DB, "owner", "t", "pause")
	if status != 200 || got["status"] != "paused" || got["communityName"] != "Group" {
		t.Fatal(status, got)
	}
}
