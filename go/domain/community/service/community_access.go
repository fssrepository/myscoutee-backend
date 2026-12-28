package service

import (
	"context"
	"github.com/fssrepository/myscoutee-backend/go/domain/accounts/repository"
	groups "github.com/fssrepository/myscoutee-backend/go/domain/groups/api"
	store "github.com/fssrepository/myscoutee-base/server/go/common/mongo"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func Actor(ctx context.Context, db *mongo.Database, profile bson.M) (string, int) {
	actor, _, status := ActorProfile(ctx, db, profile)
	return actor, status
}

func ActorProfile(ctx context.Context, db *mongo.Database, profile bson.M) (string, bson.M, int) {
	actor := text(profile, "accountUserId")
	if actor == "" {
		actor = text(profile, "userId")
	}
	if actor == "" {
		return "", nil, 401
	}
	_, _, selected, status := repository.Workspace(ctx, db, actor, groups.BaseIDs[1])
	return actor, selected, status
}

func adminFilter(actor string) bson.M {
	return bson.M{"ownerType": "community", "userId": actor, "status": "accepted", "role": "Admin"}
}
func isAdmin(ctx context.Context, db *mongo.Database, group, actor string) (bool, error) {
	if group == "" {
		return false, nil
	}
	filter := adminFilter(actor)
	filter["ownerId"] = group
	err := db.Collection("activityMembers").FindOne(ctx, filter, options.FindOne().SetProjection(bson.M{"_id": 1})).Err()
	if err == mongo.ErrNoDocuments {
		return false, nil
	}
	return err == nil, err
}

type communityMemberships struct {
	managed, joined []string
	names           map[string]string
}

func memberGroups(ctx context.Context, db *mongo.Database, actor string, adminOnly bool) (communityMemberships, error) {
	out := communityMemberships{managed: []string{}, joined: []string{}, names: map[string]string{}}
	scope := adminFilter(actor)
	fields := bson.M{"_id": 1}
	if !adminOnly {
		delete(scope, "role")
		fields["name"] = 1
	}
	members, err := store.Find[bson.M](ctx, db.Collection("activityMembers"), scope, options.Find().SetProjection(bson.M{"_id": 0, "ownerId": 1, "role": 1}))
	if err != nil || len(members) == 0 {
		return out, err
	}
	ids := make([]store.MongoID, 0, len(members))
	admins := map[string]bool{}
	for _, member := range members {
		id := text(member, "ownerId")
		ids = append(ids, store.MongoID(id))
		if member["role"] == "Admin" {
			admins[id] = true
		}
	}
	filter := bson.M{"_id": bson.M{"$in": ids, "$nin": groups.BaseIDs}, "groupType": "community", "lifecycleStatus": bson.M{"$nin": bson.A{"deleted", "under-review"}}}
	rows, err := store.Find[bson.M](ctx, db.Collection("communityGroups"), filter, options.Find().SetProjection(fields))
	for _, row := range rows {
		id := documentID(row)
		if adminOnly || admins[id] {
			out.managed = append(out.managed, id)
		}
		if !adminOnly {
			out.joined = append(out.joined, id)
			out.names[id] = text(row, "name")
		}
	}
	return out, err
}
func documentID(row bson.M) string {
	if id, ok := row["_id"].(bson.ObjectID); ok {
		return id.Hex()
	}
	if id := text(row, "_id"); id != "" {
		return id
	}
	return text(row, "id")
}

func (a audience) member(actor string) bool {
	for _, m := range a.accepted {
		if text(m, "userId") == actor {
			return true
		}
	}
	return false
}
func (a audience) selectAudience(all bool, selected []string) (bson.A, bool) {
	allowed := make(map[string]bool, len(a.accepted))
	out := bson.A{}
	for _, m := range a.accepted {
		id := text(m, "userId")
		if all && !allowed[id] {
			out = append(out, id)
		}
		allowed[id] = true
	}
	if all {
		return out, true
	}
	if selected == nil || len(selected) > 10000 {
		return nil, false
	}
	for _, id := range selected {
		available, known := allowed[id]
		if !known {
			return nil, false
		}
		if available {
			out = append(out, id)
			allowed[id] = false
		}
	}
	return out, true
}
