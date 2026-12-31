package service

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	ratings "github.com/fssrepository/myscoutee-backend/go/domain/affinity/service"
	store "github.com/fssrepository/myscoutee-base/server/go/common/mongo"
	"github.com/fssrepository/myscoutee-base/server/go/domain/chat/mapper"
)

func OrganizerContact(ctx context.Context, db *mongo.Database, id, viewer, workspace string) (*bson.M, bool, error) {
	row, err := store.One[bson.M](db.Collection("campaigns").FindOne(ctx, bson.M{"_id": store.MongoID(id), "status": "published", "workspaceGroupId": mapper.Nullable(workspace), "ownerUserId": bson.M{"$ne": viewer}}, options.FindOne().SetProjection(bson.M{"title": 1, "ownerUserId": 1})))
	if err != nil || row == nil {
		return nil, false, err
	}
	positive, err := ratings.HasPositiveCampaignRating(ctx, db, id, viewer, mapper.Text(*row, "ownerUserId"))
	return row, positive, err
}
