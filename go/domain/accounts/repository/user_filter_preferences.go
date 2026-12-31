package repository

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/fssrepository/myscoutee-backend/go/domain/accounts/dto"
	store "github.com/fssrepository/myscoutee-base/server/go/common/mongo"
	"github.com/fssrepository/myscoutee-base/server/go/common/util"
)

func Preferences(ctx context.Context, db *mongo.Database, id string) (*dto.UserGameFilterPreferences, error) {
	row, err := store.One[dto.UserGameFilterPreferences](db.Collection("userFilterPreferences").FindOne(ctx, bson.M{"userId": id}))
	if row != nil {
		row.Normalize()
	}
	return row, err
}

func SavePreferences(ctx context.Context, db *mongo.Database, id string, p *dto.UserGameFilterPreferences) error {
	return writePreferences(ctx, db, id, p, false)
}

func InitializePreferences(ctx context.Context, db *mongo.Database, id string, p *dto.UserGameFilterPreferences) error {
	return writePreferences(ctx, db, id, p, true)
}

func writePreferences(ctx context.Context, db *mongo.Database, id string, p *dto.UserGameFilterPreferences, insertOnly bool) error {
	if id == "" || p == nil {
		return nil
	}
	p.Normalize()
	now := util.ISO(time.Now())
	created := bson.M{"createdDate": now, "createdUser": id, "syncKey": util.UUID()}
	update := struct {
		Preferences *dto.UserGameFilterPreferences `bson:",inline"`
		UpdatedDate string                         `bson:"updatedDate"`
		UpdatedUser string                         `bson:"updatedUser"`
		Created     bson.M                         `bson:",inline"`
	}{Preferences: p, UpdatedDate: now, UpdatedUser: id}
	fields := bson.M{}
	if insertOnly {
		update.Created = created
		fields["$setOnInsert"] = update
	} else {
		fields["$setOnInsert"] = created
		fields["$set"] = update
	}
	_, err := db.Collection("userFilterPreferences").UpdateOne(ctx, bson.M{"userId": id}, fields, options.UpdateOne().SetUpsert(true))
	return err
}
