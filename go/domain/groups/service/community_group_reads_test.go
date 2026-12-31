package service

import (
	"slices"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/groups/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	accounts "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/controller"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func groupRows(rows ...bson.M) bson.D  { return testdb.Rows("communityGroups", rows...) }
func memberRows(rows ...bson.M) bson.D { return testdb.Rows("activityMembers", rows...) }
func userRows(rows ...bson.M) bson.D   { return testdb.Rows("users", rows...) }

func groupData() (bson.M, bson.M, bson.M) {
	return bson.M{"_id": "g", "ownerUserId": "me", "name": "Group"}, bson.M{"userId": "me", "menuCounters": bson.M{"groups_hosting": 2}}, bson.M{"_id": "m", "ownerId": "g", "userId": "me", "role": "Admin", "status": "accepted"}
}
func detailReplies() []bson.D {
	g, u, m := groupData()
	return []bson.D{memberRows(m, bson.M{"status": "unknown"}), groupRows(g), userRows(u), userRows(bson.M{"workspaceGroupId": "g", "userId": "profile"}), memberRows(bson.M{"_id": "g", "accepted": 2, "admin": true})}
}

func TestReadGroupDetail(t *testing.T) {
	g, u, m := groupData()
	for _, moderation := range []bool{false, true} {
		replies := detailReplies()
		if moderation {
			replies[0], replies[1], replies[2] = groupRows(g), userRows(u), memberRows(m)
		}
		for i := 0; i <= len(replies); i++ {
			steps := slices.Clone(replies)
			if i < len(steps) {
				steps[i] = testdb.Failure()
			}
			db := testdb.Offline(t, steps...)
			var detail bson.M
			var code int
			if moderation {
				detail, code = ModerationDetail(t.Context(), db.DB, "g")
			} else {
				detail, code = Read(t.Context(), db.DB, u, dto.Query{}, "g", false)
			}
			if i < len(steps) {
				if code != 503 || len(db.Commands) != i+1 {
					t.Fatal(moderation, i, code, db.Commands)
				}
			} else if code != 200 || detail["id"] != "g" || detail["acceptedMembers"] != 2 || detail["menuCounters"].(bson.M)["groups_hosting"] != 2 {
				t.Fatal(code, detail)
			}
		}
	}
	if _, code := ModerationDetail(t.Context(), testdb.Offline(t, groupRows(g), userRows()).DB, "g"); code != 404 {
		t.Fatal(code)
	}
	if _, err := memberCounts(t.Context(), testdb.Offline(t, memberRows(bson.M{"accepted": bson.A{}})).DB, []string{"g"}); err == nil {
		t.Fatal("invalid group count")
	}
}

func TestGroupReadValidation(t *testing.T) {
	_, user, _ := groupData()
	account := bson.M{"accountUserId": "me"}
	for _, tc := range []struct {
		profile bson.M
		q       dto.Query
		sync    bool
		code    int
		steps   []bson.D
	}{
		{account, dto.Query{}, false, 503, []bson.D{testdb.Failure()}},
		{account, dto.Query{}, false, 401, []bson.D{userRows()}},
		{user, dto.Query{}, true, 400, nil},
		{user, dto.Query{KnownItems: make([]dto.KnownGroup, 501)}, true, 400, nil},
		{user, dto.Query{Bucket: "unknown"}, false, 400, nil},
		{user, dto.Query{Bucket: "hosting", Sort: "bad"}, false, 400, nil},
		{user, dto.Query{Bucket: "hosting", Cursor: "x"}, false, 400, nil},
		{user, dto.Query{Bucket: "hosting", Cursor: "-1"}, false, 400, nil},
		{account, dto.Query{Bucket: "explore"}, false, 200, []bson.D{userRows(user), memberRows(), groupRows()}},
	} {
		db := testdb.Offline(t, tc.steps...)
		row, status := Read(t.Context(), db.DB, tc.profile, tc.q, "", tc.sync)
		if status != tc.code || len(db.Commands) != len(tc.steps) || status == 200 && row["total"] != 0 {
			t.Fatal(status, row, db.Commands)
		}
	}
	for _, steps := range [][]bson.D{{groupRows()}, {groupRows(bson.M{"visibility": "invitation"})}, {groupRows(bson.M{"_id": "g"}), userRows()}} {
		if _, code := ordered(t.Context(), testdb.Offline(t, steps...).DB, user, nil, dto.Query{}, "g"); code != 404 {
			t.Fatal(code)
		}
	}
	rows, code := ordered(t.Context(), testdb.Offline(t, groupRows(bson.M{"_id": "myscoutee-work"}), userRows()).DB, user, nil, dto.Query{}, "myscoutee-work")
	if code != 200 || len(rows) != 1 || !rows[0].base {
		t.Fatal(code, rows)
	}
}

func TestGroupPageAndSync(t *testing.T) {
	g, u, m := groupData()
	other := bson.M{"ownerId": "h", "status": "pending"}
	own := map[string]bson.M{"g": m, "h": other}
	if filter := groupFilter(own, dto.Query{Bucket: "hosting", Category: "sport"}, ""); filter["category"] != "sport" || !slices.Equal(filter["_id"].(bson.M)["$in"].([]string), []string{"g"}) {
		t.Fatal(filter)
	}
	if filter := groupFilter(own, dto.Query{Bucket: "trash"}, ""); filter["lifecycleStatus"] != nil {
		t.Fatal(filter)
	}
	base := bson.M{"_id": "myscoutee-work", "ownerUserId": "me"}
	h := bson.M{"_id": "h", "ownerUserId": "me"}
	read := func(q dto.Query, sync bool, groups ...bson.M) bson.M {
		t.Helper()
		db := testdb.Offline(t, memberRows(m, other), groupRows(groups...), userRows(u), userRows(), memberRows())
		page, status := Read(t.Context(), db.DB, u, q, "", sync)
		if status != 200 {
			t.Fatal(status, db.Commands)
		}
		return page
	}
	page := read(dto.Query{Bucket: "explore", Limit: 1}, false, h, g, base, bson.M{"_id": "orphan"})
	first := page["items"].([]bson.M)[0]
	if first["id"] != "myscoutee-work" || page["total"] != 3 || page["nextCursor"] != "1" || page["context"].(bson.M)["hosting"] != 2 {
		t.Fatal(page)
	}
	next := read(dto.Query{Bucket: "hosting", Cursor: "1", Limit: 5}, false, base, h, g)
	items := next["items"].([]bson.M)
	if len(items) != 2 || items[0]["id"] != "g" || items[1]["id"] != "h" || next["nextCursor"] != nil {
		t.Fatal(next)
	}
	q := dto.Query{Bucket: "explore", TailID: "myscoutee-work", KnownItems: []dto.KnownGroup{{ID: "myscoutee-work", Revision: first["revision"].(string)}, {ID: "h", Revision: "old"}, {ID: "gone"}, {ID: "gone"}}}
	sync := read(q, true, h, g, base)
	changes := sync["upserts"].([]bson.M)
	if len(changes) != 1 || changes[0]["id"] != "h" || !slices.Equal(sync["removedIds"].([]string), []string{"gone"}) {
		t.Fatal(sync)
	}
}

func TestMembershipSelection(t *testing.T) {
	groups := groupRows(bson.M{"_id": "c", "groupType": "community"}, bson.M{"_id": "d", "groupType": "other"})
	members := memberRows(bson.M{"ownerId": "c", "userId": "me"}, bson.M{"ownerId": "d", "userId": "you"}, bson.M{"ownerId": "unknown", "userId": "me"}, bson.M{"ownerId": "c", "userId": "unknown"})
	profiles := map[accounts.ProfileKey]bool{{Account: "me"}: true, {Workspace: "c", Account: "me"}: true, {Workspace: "d", Account: "you"}: true}
	got, err := Memberships(t.Context(), testdb.Offline(t, groups, members).DB, profiles)
	if err != nil || len(got) != 2 || !slices.Equal(got["me"], []string{"dating", "community"}) || !slices.Equal(got["you"], []string{"dating"}) {
		t.Fatal(got, err)
	}
	cursor := bson.D{{Key: "ok", Value: 1}, {Key: "cursor", Value: bson.M{"id": int64(5), "ns": "test.communityGroups", "firstBatch": bson.A{}}}}
	for _, steps := range [][]bson.D{{testdb.Failure()}, {groupRows(bson.M{"_id": false})}, {cursor, testdb.Failure()}, {groups, testdb.Failure()}, {groups, memberRows(bson.M{"ownerId": false})}} {
		if _, err := Memberships(t.Context(), testdb.Offline(t, steps...).DB, profiles); err == nil {
			t.Fatal(steps)
		}
	}
}

func TestNotificationWorkspaces(t *testing.T) {
	const work = "myscoutee-work"
	for _, ids := range [][]string{nil, {work, "team"}} {
		db := testdb.Offline(t, groupRows(bson.M{}, bson.M{"_id": work}, bson.M{"_id": "team", "groupType": "work", "name": "Team"}))
		spaces, err := NotificationWorkspaces(t.Context(), db.DB, ids)
		_, community := spaces["myscoutee-community"]
		if err != nil || community != (ids == nil) || spaces[work].BaseID != work || spaces["team"].BaseID != work || spaces["team"].Name != "Team" || db.Commands[0].Lookup("projection", "name").IsZero() != (ids == nil) {
			t.Fatal(spaces, err, db.Commands)
		}
	}
	if _, err := NotificationWorkspaces(t.Context(), testdb.Offline(t, testdb.Failure()).DB, nil); err == nil {
		t.Fatal("query failure")
	}
}

func TestGroupProductFilter(t *testing.T) {
	for _, kind := range []string{"work", "community"} {
		q := dto.Query{GroupType: kind, Bucket: "explore", Category: "sport"}
		f := groupFilter(nil, q, "")
		if f["groupType"] != kind || f["category"] != "sport" || f["visibility"] == nil {
			t.Fatal(f)
		}
		if got := groupFilter(nil, q, "direct"); len(got) != 1 || got["_id"] != "direct" {
			t.Fatal(got)
		}
	}
	legacy := groupFilter(nil, dto.Query{GroupType: "dating"}, "")["groupType"].(bson.M)["$in"].(bson.A)
	if !slices.Equal(legacy, bson.A{"dating", nil, ""}) {
		t.Fatal(legacy)
	}
	if groupFilter(nil, dto.Query{}, "")["groupType"] != nil {
		t.Fatal("unscoped list filtered")
	}
}

func TestGroupSnapshotUsesOneMembershipAndProfileRead(t *testing.T) {
	g, u, m := groupData()
	g["category"] = "friends"
	steps := []bson.D{
		memberRows(m, bson.M{"ownerId": "another", "status": "pending", "requestKind": "invite"}, bson.M{"ownerId": "removed", "status": "accepted"}, bson.M{"ownerId": "other-product", "status": "accepted", "role": "Admin"}),
		groupRows(g, bson.M{"_id": "another"}, bson.M{"_id": "removed", "lifecycleStatus": "deleted"}),
		userRows(bson.M{"workspaceGroupId": "g", "userId": "profile"}), userRows(u), memberRows(),
	}
	q := dto.Query{GroupType: "work", Bucket: "hosting", Category: "friends", KnownItems: []dto.KnownGroup{}}
	for _, sync := range []bool{false, true} {
		db := testdb.Offline(t, steps...)
		result, code := Read(t.Context(), db.DB, u, q, "", sync)
		snapshot, _ := result["context"].(bson.M)
		if code != 200 || result["total"] != 1 || snapshot["hosting"] != 1 || snapshot["invitations"] != 1 || snapshot["participation"] != 0 || len(db.Commands) != len(steps) || db.Commands[1].Lookup("filter", "groupType").StringValue() != "work" {
			t.Fatal(code, result, db.Commands)
		}
		rows := snapshot["workspaces"].([]bson.M)
		if len(rows) != 2 || rows[0]["profileId"] != "profile" {
			t.Fatal(rows)
		}
	}
	for i := 1; i <= 2; i++ {
		db := testdb.Offline(t, append(slices.Clone(steps[:i]), testdb.Failure())...)
		if _, code := Read(t.Context(), db.DB, u, q, "", false); code != 503 {
			t.Fatal(code)
		}
	}
	q.Cursor = "1"
	db := testdb.Offline(t, memberRows(m), groupRows(g), userRows(u))
	result, code := Read(t.Context(), db.DB, u, q, "", false)
	if code != 200 || result["context"] != nil || len(db.Commands) != 3 {
		t.Fatal(code, result)
	}
	q.Cursor, q.Bucket = "", "explore"
	db = testdb.Offline(t, memberRows(m), groupRows(g), userRows(), groupRows())
	result, code = Read(t.Context(), db.DB, u, q, "", false)
	if code != 200 || result["context"].(bson.M)["hosting"] != 1 || result["total"] != 0 {
		t.Fatal(code, result)
	}
}
