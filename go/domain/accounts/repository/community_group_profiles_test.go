package repository

import (
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestWorkspaceAdmission(t *testing.T) {
	if err := Admit(t.Context(), nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	row := bson.M{"_id": "g", "policy": bson.M{"workspace": true}}
	db := testdb.Offline(t, testdb.Written(1), testdb.Written(1))
	if err := Admit(t.Context(), db.DB, row, bson.M{"userId": "a", "email": "private"}); err != nil {
		t.Fatal(err)
	}
	if err := Activate(t.Context(), db.DB, "a", "g"); err != nil {
		t.Fatal(err)
	}
	op := db.Commands[0].Lookup("updates", "0").Document()
	if !op.Lookup("upsert").Boolean() || op.Lookup("q", "accountUserId").StringValue() != "a" || op.Lookup("u", "$setOnInsert", "email").Type != 0 || db.Commands[1].Lookup("updates", "0", "u", "$set", "activeWorkspaceGroupId").StringValue() != "g" {
		t.Fatal(db.Commands)
	}
	group, missing, fail := testdb.Rows("communityGroups", row), testdb.Rows("data"), testdb.Failure()
	found := testdb.Rows("users", bson.M{"userId": "a"})
	for _, tc := range []struct {
		steps []bson.D
		want  int
	}{
		{[]bson.D{fail}, 503}, {[]bson.D{missing}, 404}, {[]bson.D{testdb.Rows("communityGroups", bson.M{"groupType": "unknown"})}, 404},
		{[]bson.D{testdb.Rows("communityGroups", bson.M{"lifecycleStatus": "deleted"})}, 403},
		{[]bson.D{testdb.Rows("communityGroups", bson.M{})}, 403},
		{[]bson.D{group, fail}, 503}, {[]bson.D{group, missing}, 403}, {[]bson.D{group, found, fail}, 503}, {[]bson.D{group, found, missing}, 409}, {[]bson.D{group, found, found}, 0},
	} {
		db := testdb.Offline(t, tc.steps...)
		g, m, u, status := Workspace(t.Context(), db.DB, "a", "g")
		if status != tc.want || len(db.Commands) != len(tc.steps) || status == 0 && (g["_id"] != "g" || m["userId"] != "a" || u["userId"] != "a") {
			t.Fatal(status, g, m, u)
		}
	}
}

func TestApplyWorkspacePolicy(t *testing.T) {
	empty, w, fail := testdb.Rows("data"), testdb.Written(1), testdb.Failure()
	members := testdb.Rows("activityMembers", bson.M{"userId": "a"}, bson.M{}, bson.M{"userId": "b"})
	existing := testdb.Rows("users", bson.M{"accountUserId": "b"})
	account := testdb.Rows("users", bson.M{"userId": "a"})
	for _, tc := range []struct {
		enabled  bool
		required []string
		steps    []bson.D
		failed   bool
	}{
		{true, nil, []bson.D{fail}, true}, {true, nil, []bson.D{members, fail}, true}, {true, nil, []bson.D{members, existing, fail}, true},
		{true, nil, []bson.D{members, existing, account, fail}, true},
		{false, []string{"name"}, []bson.D{members, existing, empty}, false},
		{true, nil, []bson.D{empty, empty}, false},
		{true, []string{"name"}, []bson.D{members, existing, account, w, w}, false},
	} {
		db := testdb.Offline(t, tc.steps...)
		if err := ApplyPolicy(t.Context(), db.DB, "g", tc.enabled, tc.required); (err != nil) != tc.failed || len(db.Commands) != len(tc.steps) {
			t.Fatal(err, len(db.Commands))
		}
		if len(tc.steps) == 5 {
			if db.Commands[2].Lookup("filter", "userId", "$in", "0").StringValue() != "a" || db.Commands[3].Lookup("updates", "0", "q", "accountUserId").StringValue() != "a" || db.Commands[4].Lookup("updates", "0", "arrayFilters", "0", "required.labelKey", "$in", "0").StringValue() != "name" {
				t.Fatal(db.Commands)
			}
		}
	}
}
