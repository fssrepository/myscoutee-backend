package service

import (
	"slices"
	"testing"

	groups "github.com/fssrepository/myscoutee-backend/go/domain/groups/api"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	accounts "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/controller"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestWorkspaceAvailabilityInDemoSelector(t *testing.T) {
	ctx := t.Context()
	work := groups.BaseID("work")
	profiles := map[accounts.ProfileKey]bool{{Account: "member"}: true, {Workspace: work, Account: "member"}: true}
	db := testdb.Offline(t,
		testdb.Rows("communityGroups", bson.M{"_id": work, "groupType": "work"}),
		testdb.Rows("activityMembers", bson.M{"ownerId": work, "userId": "member"}))
	list, err := Memberships(ctx, db.DB, profiles)
	if err != nil || !slices.Equal(list["member"], []string{"dating", "work"}) {
		t.Fatal(list, err)
	}
}
