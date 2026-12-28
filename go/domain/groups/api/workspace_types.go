package api

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/fssrepository/myscoutee-base/server/go/common/config/mongo"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

type WorkspaceTypes []string

var AllTypes = WorkspaceTypes{"dating", "work", "community"}

// Follow the existing deployment change stream. Profile selection runs on every
// authenticated request, so it must not query configuration per request.
var workspaceTypes sync.Map // *mongo.Database -> immutable WorkspaceTypes

func EnabledTypes(db *mongo.Database) WorkspaceTypes {
	if enabled, ok := workspaceTypes.Load(db); ok {
		return enabled.(WorkspaceTypes)
	}
	return AllTypes
}

func (types WorkspaceTypes) Allows(kind string) bool {
	if kind == "" {
		kind = "dating"
	}
	return slices.Contains(types, kind)
}

func (types WorkspaceTypes) AllowsBase(id string) bool {
	return slices.ContainsFunc(types, func(kind string) bool { return BaseID(kind) == id })
}

func (types WorkspaceTypes) Filter(filter bson.M) bson.M {
	if len(types) == len(AllTypes) {
		return filter
	}
	allowed := bson.A{}
	for _, kind := range types {
		allowed = append(allowed, kind)
	}
	if types.Allows("dating") {
		allowed = append(allowed, nil, "")
	}
	filter["groupType"] = bson.M{"$in": allowed}
	return filter
}

func WatchWorkspaceTypes(ctx context.Context, db *mongo.Database, changes *mongoconfig.Changes) error {
	refresh := func(ctx context.Context) (time.Time, error) {
		var row struct {
			Types []string `bson:"enabledWorkspaceTypes"`
		}
		err := db.Collection("deploymentConfigurations").FindOne(ctx, bson.M{"_id": "deployment-configuration"}, options.FindOne().SetProjection(bson.M{"enabledWorkspaceTypes": 1})).Decode(&row)
		if err != nil && err != mongo.ErrNoDocuments {
			return time.Time{}, err
		}
		enabled := WorkspaceTypes{}
		for _, kind := range AllTypes {
			if row.Types == nil || slices.Contains(row.Types, kind) {
				enabled = append(enabled, kind)
			}
		}
		workspaceTypes.Store(db, enabled)
		return time.Time{}, nil
	}
	if _, err := refresh(ctx); err != nil {
		return err
	}
	if changes != nil {
		changes.Watch(mongoconfig.Subscription{Name: "workspace-types", Collections: []string{"deploymentConfigurations"}, Fields: []string{"enabledWorkspaceTypes"}, Run: refresh})
	}
	return nil
}
