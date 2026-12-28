package service

import (
	"net/http/httptest"
	"testing"

	groups "github.com/fssrepository/myscoutee-backend/go/domain/groups/api"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	base "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestWorkspaceSelectionAfterDisable(t *testing.T) {
	ctx := t.Context()
	const path = "/auth/me/profile-ext"
	for _, tc := range []struct {
		method, url    string
		code, commands int
	}{
		{"GET", path, 0, 3}, {"GET", path + "?groupId=old", 404, 2}, {"POST", "/events", 404, 2},
	} {
		db := testdb.Offline(t, testdb.Rows("deploymentConfigurations", bson.M{"enabledWorkspaceTypes": bson.A{"dating"}}), testdb.Rows("communityGroups", bson.M{"groupType": "work"}), testdb.Written(1))
		if err := groups.WatchWorkspaceTypes(ctx, db.DB, nil); err != nil {
			t.Fatal(err)
		}
		p := &base.Principal{}
		p.User = bson.M{"userId": "account", "activeWorkspaceGroupId": "old"}
		got := Select(ctx, base.Accounts{Sessions: base.Sessions{DB: db.DB}}, p, httptest.NewRequest(tc.method, tc.url, nil))
		if got != tc.code || len(db.Commands) != tc.commands {
			t.Fatal(tc, got, db.Commands)
		}
	}
}
