package repository

import (
	"context"
	"errors"
	"strings"

	"github.com/fssrepository/myscoutee-base/server/go/domain/chat/dto"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func SavedContacts(ctx context.Context, db *mongo.Database, actor string, targets []string) (bool, error) {
	count, err := db.Collection("navigatorContacts").CountDocuments(ctx, bson.M{"userId": actor, "contacts.userId": bson.M{"$all": targets}}, options.Count().SetLimit(1))
	return count > 0, err
}

func SavedCandidateIDs(ctx context.Context, db *mongo.Database, actor string) ([]string, error) {
	var saved struct {
		Contacts []struct {
			UserID string `bson:"userId"`
			ID     string `bson:"id"`
		} `bson:"contacts"`
	}
	err := db.Collection("navigatorContacts").FindOne(ctx, bson.M{"userId": actor}, options.FindOne().SetProjection(bson.M{"contacts.userId": 1, "contacts.id": 1})).Decode(&saved)
	if err == mongo.ErrNoDocuments {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(saved.Contacts))
	for _, c := range saved.Contacts {
		id := strings.TrimSpace(c.UserID)
		if id == "" {
			id = strings.TrimSpace(c.ID)
		}
		if id != "" {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

type contactProfile struct {
	Contacts []dto.NavigatorContact `bson:"contacts"`
}

func Contacts(ctx context.Context, db *mongo.Database, actor string) ([]dto.NavigatorContact, error) {
	var p contactProfile
	err := db.Collection("navigatorContacts").FindOne(ctx, bson.M{"userId": actor}).Decode(&p)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return []dto.NavigatorContact{}, nil
	}
	return p.Contacts, err
}

func UpdateContacts(ctx context.Context, db *mongo.Database, actor string, contacts []dto.NavigatorContact, remove, now string) ([]dto.NavigatorContact, error) {
	var update any = bson.M{"$set": bson.M{"contacts": contacts, "updatedAtIso": now}}
	if remove != "" {
		update = bson.M{"$pull": bson.M{"contacts": bson.M{"id": remove}}, "$set": bson.M{"updatedAtIso": now}}
	}
	var p contactProfile
	err := db.Collection("navigatorContacts").FindOneAndUpdate(ctx, bson.M{"userId": actor}, update, options.FindOneAndUpdate().SetUpsert(remove == "").SetReturnDocument(options.After)).Decode(&p)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return []dto.NavigatorContact{}, nil
	}
	if err != nil {
		return nil, err
	}
	return p.Contacts, nil
}

func SetContactCount(ctx context.Context, db *mongo.Database, actor string, count int) error {
	set := bson.M{"activities": bson.M{"$mergeObjects": bson.A{bson.M{"$ifNull": bson.A{"$activities", bson.M{}}}, bson.M{"contacts": count}}}}
	_, err := db.Collection("users").UpdateOne(ctx, bson.M{"userId": actor}, bson.A{bson.M{"$set": set}})
	return err
}

func EnsureContactIndexes(ctx context.Context, db *mongo.Database) error {
	if _, err := db.Collection("users").Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "blockedUserIds", Value: 1}},
		Options: options.Index().SetName("users_blocked_user_ids").SetSparse(true),
	}); err != nil {
		return err
	}
	_, err := db.Collection("navigatorContacts").Indexes().CreateOne(ctx, mongo.IndexModel{Keys: bson.D{{Key: "userId", Value: 1}}, Options: options.Index().SetName("navigator_contacts_user_id").SetUnique(true)})
	return err
}
