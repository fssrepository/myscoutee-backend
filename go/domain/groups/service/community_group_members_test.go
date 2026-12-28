package service

import (
	"testing"

	groups "github.com/fssrepository/myscoutee-backend/go/domain/groups/api"
	"github.com/fssrepository/myscoutee-backend/go/domain/groups/dto"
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

func TestDisabledWorkspaceCannotBeSavedJoinedOrInvited(t *testing.T) {
	disabled := bson.M{"_id": "w", "groupType": "work"}
	db := testdb.Offline(t, testdb.Rows("deploymentConfigurations", bson.M{"enabledWorkspaceTypes": bson.A{"community"}}),
		testdb.Rows("communityGroups", disabled), testdb.Rows("communityGroups", disabled), testdb.Rows("communityGroups", disabled))
	ctx := t.Context()
	if err := groups.WatchWorkspaceTypes(ctx, db.DB, nil); err != nil {
		t.Fatal(err)
	}
	user := bson.M{"userId": "admin"}
	q := dto.Save{Name: "Test", Category: "work", Visibility: "public", Policy: &dto.GroupPolicy{RequiredFields: []string{}}}
	if _, code := Save(ctx, db.DB, user, q, nil); code != 403 {
		t.Fatal("implicit Dating", code)
	}
	work := "work"
	q.GroupType = &work
	if _, code := Save(ctx, db.DB, user, q, nil); code != 403 {
		t.Fatal("create", code)
	}
	q.ID = "w"
	if _, code := Save(ctx, db.DB, user, q, nil); code != 404 {
		t.Fatal("edit", code)
	}
	if _, code := Join(ctx, db.DB, user, "w", nil); code != 404 {
		t.Fatal("join", code)
	}
	if _, code := Invite(ctx, db.DB, user, "w", []string{"friend"}, nil); code != 404 {
		t.Fatal("invite", code)
	}
	if len(db.Commands) != 4 {
		t.Fatal(db.Commands)
	}
}

func TestGroupOrderUsesDistanceOnlyWhenRequested(t *testing.T) {
	user := func(id string, lat float64) bson.M {
		return bson.M{"userId": id, "locationCoordinates": bson.M{"latitude": lat, "longitude": 15.0}}
	}
	for sort, first := range map[string]string{"updated": "a", "distance": "b"} {
		db := testdb.Offline(t, testdb.Rows("communityGroups", bson.M{"_id": "a", "ownerUserId": "far", "updatedAtIso": "2026-03-02"}, bson.M{"_id": "b", "ownerUserId": "near", "updatedAtIso": "2026-03-01"}), testdb.Rows("users", user("far", 49), user("near", 48.01)))
		rows, code := ordered(t.Context(), db.DB, user("me", 48), nil, dto.Query{Bucket: "explore", Sort: sort}, "")
		if code != 200 || len(rows) != 2 || rows[0].id != first {
			t.Fatal(sort, code, rows)
		}
	}
}
