package service

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	groupapi "github.com/fssrepository/myscoutee-backend/go/domain/groups/api"
	accounts "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/controller"
)

// A selector entry requires both a group profile and accepted membership.
func Memberships(ctx context.Context, db *mongo.Database, profiles map[accounts.ProfileKey]bool) (map[string][]string, error) {
	enabled := groupapi.EnabledTypes(db)
	result := map[string][]string{}
	if enabled.Allows("dating") {
		for key := range profiles {
			if key.Workspace == "" {
				result[key.Account] = []string{"dating"}
			}
		}
		if len(enabled) == 1 {
			return result, nil
		}
	}
	groups, err := db.Collection("communityGroups").Find(ctx, enabled.Filter(bson.M{"_id": bson.M{"$in": groupapi.BaseIDs}, "lifecycleStatus": bson.M{"$ne": "deleted"}, "policy.workspace": true}), options.Find().SetProjection(bson.M{"groupType": 1}))
	if err != nil {
		return nil, err
	}
	defer groups.Close(ctx)
	types := map[string]string{}
	for groups.Next(ctx) {
		var row struct {
			ID   string `bson:"_id"`
			Kind string `bson:"groupType"`
		}
		if err := groups.Decode(&row); err != nil {
			return nil, err
		}
		if row.Kind != "work" && row.Kind != "community" {
			row.Kind = "dating"
		}
		types[row.ID] = row.Kind
	}
	if err := groups.Err(); err != nil {
		return nil, err
	}
	matches, err := db.Collection("activityMembers").Find(ctx, bson.M{"ownerType": "community", "ownerId": bson.M{"$in": groupapi.BaseIDs}, "status": "accepted"}, options.Find().SetProjection(bson.M{"ownerId": 1, "userId": 1}).SetSort(bson.D{{Key: "ownerId", Value: 1}}))
	if err != nil {
		return nil, err
	}
	defer matches.Close(ctx)
	for matches.Next(ctx) {
		var m struct {
			Owner string `bson:"ownerId"`
			User  string `bson:"userId"`
		}
		if err := matches.Decode(&m); err != nil {
			return nil, err
		}
		if kind, ok := types[m.Owner]; ok && profiles[accounts.ProfileKey{Workspace: m.Owner, Account: m.User}] {
			result[m.User] = append(result[m.User], kind)
		}
	}
	return result, matches.Err()
}
