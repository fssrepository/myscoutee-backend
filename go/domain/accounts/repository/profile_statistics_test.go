package repository

import (
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestProfileStatistics(t *testing.T) {
	for _, reply := range []bson.D{testdb.Failure(), testdb.Rows("users", bson.M{"userId": 4})} {
		if _, err := ReadProfileStatistics(t.Context(), testdb.Offline(t, reply).DB, nil); err == nil {
			t.Fatal("read")
		}
	}
	db := testdb.Offline(t, testdb.Rows("users",
		bson.M{"userId": "admin-demo-ava"},
		bson.M{"userId": "deleted", "status": "D"}, bson.M{"userId": "blocked", "status": "B"}, bson.M{"userId": "inactive", "status": "I"},
		bson.M{"userId": "a", "status": "F", "gender": "female", "gameSettings": bson.M{"enabled": false}},
		bson.M{"userId": "b", "gender": "male", "gameSettings": bson.M{"enabled": true}},
		bson.M{"userId": "c", "gender": "nő", "hostTier": "Admin"},
		bson.M{"_id": "d", "profileStatus": " PUBLIC "}, bson.M{}))
	p, err := ReadProfileStatistics(t.Context(), db.DB, new("group"))
	if err != nil || p.GameOff != 1 || p.Status["public"] != 4 || p.Visibility["friends only"] != 1 || p.GraphGenders["c"] != "female" || p.GraphGenders["b"] != "male" || p.Genders["other"] != 2 || p.Genders["female"] != 1 || p.Genders["male"] != 1 || len(p.Active) != 4 || p.Active["d"] != "public" || p.Names["admin-demo-ava"] == "" {
		t.Fatal(p, err)
	}
	if db.Commands[0].Lookup("filter", "workspaceGroupId").StringValue() != "group" {
		t.Fatal(db.Commands)
	}
}
func TestAdminProfiles(t *testing.T) {
	db := testdb.Offline(t, testdb.Rows("users"), testdb.Rows("users", bson.M{}), testdb.Failure(), testdb.Written(1))
	for i := range 3 {
		got, err := HasAdminProfiles(t.Context(), db.DB, nil)
		if got != (i == 1) || (err != nil) != (i == 2) {
			t.Fatal(got, err)
		}
	}
	if err := RefreshAdminProfiles(t.Context(), db.DB, new("g"), 3, 4); err != nil {
		t.Fatal(err)
	}
	update := db.Commands[3].Lookup("updates", "0").Document()
	patch := update.Lookup("u", "0", "$set", "activities", "$mergeObjects", "1").Document()
	if !update.Lookup("multi").Boolean() || update.Lookup("q", "workspaceGroupId").StringValue() != "g" || patch.Lookup("adminJobs").AsInt64() != 3 || patch.Lookup("adminMetrics").AsInt64() != 4 {
		t.Fatal(update)
	}
}
