package service

import (
	"net/http/httptest"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	base "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestWorkspaceSelectionAfterRemoval(t *testing.T) {
	ctx := t.Context()
	const path = "/auth/me/profile-ext"
	for _, tc := range []struct {
		method, url    string
		code, commands int
	}{
		{"GET", path, 0, 2}, {"GET", path + "?groupId=old", 404, 1}, {"POST", "/events", 404, 1},
	} {
		db := testdb.Offline(t, testdb.Rows("communityGroups"), testdb.Written(1))
		p := &base.Principal{}
		p.User = bson.M{"userId": "account", "activeWorkspaceGroupId": "old"}
		got := Select(ctx, base.Accounts{Sessions: base.Sessions{DB: db.DB}}, p, httptest.NewRequest(tc.method, tc.url, nil))
		if got != tc.code || len(db.Commands) != tc.commands {
			t.Fatal(tc, got, db.Commands)
		}
	}
}

func TestWorkspaceSelection(t *testing.T) {
	const ext = "/auth/me/profile-ext"
	fail, empty := testdb.Failure(), accountRows()
	group := accountRows(bson.M{"_id": "g", "groupType": "work", "policy": bson.M{"workspace": true}})
	member, profile := accountRows(bson.M{"userId": "a"}), accountRows(bson.M{"userId": "selected"})
	for _, tc := range []struct {
		path, active string
		code         int
		steps        []bson.D
	}{
		{"/groups", "old", 0, nil}, {"/auth/me", "", 0, nil}, {"/events", "", 0, nil},
		{ext, "missing", 503, []bson.D{empty, fail}},
		{ext, "", 0, nil},
		{ext, "g", 0, []bson.D{group, member, profile}},
		{"/events", "g", 0, []bson.D{group, member, profile}},
	} {
		db := testdb.Offline(t, tc.steps...)
		p := &base.Principal{User: bson.M{"userId": "a", "activeWorkspaceGroupId": tc.active}}
		got := Select(t.Context(), base.Accounts{Sessions: base.Sessions{DB: db.DB}}, p, httptest.NewRequest("GET", tc.path, nil))
		if got != tc.code || len(db.Commands) != len(tc.steps) || (p.Workspace != nil) != (tc.path == ext && tc.active != "" && tc.code == 0) || got == 0 && len(tc.steps) > 0 && p.User["userId"] != "selected" {
			t.Fatal(tc, got, p, db.Commands)
		}
	}
}
