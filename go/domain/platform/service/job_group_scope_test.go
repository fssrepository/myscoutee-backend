package service

import (
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestWorkspaceDirectoryAndCountries(t *testing.T) {
	db := testdb.Offline(t, testdb.Rows("communityGroups", bson.M{"_id": "a", "groupType": "work"}, bson.M{"_id": "other", "groupType": "unknown"}), testdb.Failure(), testdb.Rows("countryPartitions", bson.M{"countryCode": "HU"}))
	groups, err := WorkspaceBaseIDs(t.Context(), db.DB)
	if err != nil || groups["a"] != "myscoutee-work" || len(groups) != 3 {
		t.Fatal(groups, err)
	}
	if groups, err = WorkspaceBaseIDs(t.Context(), db.DB); err == nil || groups != nil {
		t.Fatal(groups, err)
	}
	countries, err := SupportedCountries(t.Context(), db.DB)
	if err != nil || len(countries) != 1 || countries[0]["countryCode"] != "HU" {
		t.Fatal(countries, err)
	}
	cmd := db.Commands[2]
	if cmd.Lookup("sort", "countryCode").AsInt64() != 1 || cmd.Lookup("filter", "geometry", "$ne").Type != bson.TypeNull || cmd.Lookup("filter", "partitionKey", "$nin", "1").StringValue() != "" || cmd.Lookup("projection", "_id").AsInt64() != 0 {
		t.Fatal(cmd)
	}
}

func TestOwnedJobWorkspaceResolution(t *testing.T) {
	owner := testdb.Rows("assets", bson.M{"ownerUserId": "owner", "creatorUserId": "creator"})
	creator := testdb.Rows("events", bson.M{"creatorUserId": "creator"})
	user := testdb.Rows("users", bson.M{"workspaceGroupId": "space"})
	for _, tc := range []struct {
		name, collection, want string
		fail                   bool
		steps                  []bson.D
	}{
		{"missing", "events", "", false, []bson.D{testdb.Rows("events")}},
		{"read failure", "assets", "", true, []bson.D{testdb.Failure()}},
		{"direct", "events", "myscoutee-community", false, []bson.D{testdb.Rows("events", bson.M{"workspaceGroupId": "myscoutee-community", "creatorUserId": "creator"})}},
		{"no owner", "assets", "", false, []bson.D{testdb.Rows("assets", bson.M{})}},
		{"deleted owner", "assets", "", false, []bson.D{owner, testdb.Rows("users")}},
		{"owner read failure", "assets", "", true, []bson.D{owner, testdb.Failure()}},
		{"global creator", "events", "", false, []bson.D{creator, testdb.Rows("users", bson.M{})}},
		{"unknown workspace", "events", "", false, []bson.D{creator, user, testdb.Rows("communityGroups")}},
		{"directory failure", "assets", "", true, []bson.D{owner, user, testdb.Failure()}},
		{"resolved owner", "assets", "myscoutee-work", false, []bson.D{owner, user, testdb.Rows("communityGroups", bson.M{"_id": "space", "groupType": "work"})}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			lookup, key, actor := AssetJobGroup, "assetId", "owner"
			if tc.collection == "events" {
				lookup, key, actor = EventJobGroup, "sourceId", "creator"
			}
			group, err := lookup(t.Context(), db.DB, "item")
			if (err != nil) != tc.fail || (group == nil) != (tc.want == "") || group != nil && *group != tc.want || len(db.Commands) != len(tc.steps) {
				t.Fatal(group, err, db.Commands)
			}
			if db.Commands[0].Lookup("find").StringValue() != tc.collection || db.Commands[0].Lookup("filter", key).StringValue() != "item" {
				t.Fatal(db.Commands)
			}
			if len(tc.steps) > 1 && db.Commands[1].Lookup("filter", "userId").StringValue() != actor {
				t.Fatal(db.Commands)
			}
		})
	}
}
