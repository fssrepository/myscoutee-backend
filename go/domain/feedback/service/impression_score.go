package service

import (
	"context"
	"time"

	store "github.com/fssrepository/myscoutee-base/server/go/common/mongo"
	"github.com/fssrepository/myscoutee-base/server/go/common/util"
	accounts "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

type impressionEvent struct {
	sent            bool
	points, ratings int
}

// One activity per completed event. Average the primary ratings so room size
// and multiple copies of the event cannot multiply the quality bonus.
func impressionScores(ids []string, events, answers []bson.M, now time.Time) map[string]int {
	byUser := make(map[string]map[string]*impressionEvent, len(ids))
	for _, uid := range ids {
		byUser[uid] = map[string]*impressionEvent{}
	}
	for _, event := range events {
		id, status := text(event, "sourceId"), text(event, "status")
		if id == "" || !unlocked(event, now) || event["generated"] == true || text(event, "cancelledAtIso") != "" || (status != "" && status != "A" && status != "I") {
			continue
		}
		for _, uid := range append(accounts.ProfileStrings(event["acceptedMemberUserIds"]), text(event, "creatorUserId")) {
			if entries := byUser[uid]; entries != nil {
				entries[id] = &impressionEvent{}
			}
		}
	}
	for _, answer := range answers {
		viewer, target, id := text(answer, "viewerUserId"), text(answer, "targetUserId"), text(answer, "eventId")
		if viewer == "" || viewer == target {
			continue
		}
		var points int
		switch text(answer, "primaryValue") {
		case "excellent", "great":
			points = 3
		case "good", "reliable":
			points = 2
		case "mixed", "neutral":
			points = 1
		case "needs-work", "rough":
		default:
			continue
		}
		if entry := byUser[viewer][id]; entry != nil {
			entry.sent = true
		}
		if entry := byUser[target][id]; entry != nil {
			entry.points += points
			entry.ratings++
		}
	}
	result := make(map[string]int, len(ids))
	for uid, entries := range byUser {
		total := 2 * len(entries)
		for _, entry := range entries {
			if entry.sent {
				total++
			}
			if entry.ratings > 0 {
				total += (entry.points + entry.ratings/2) / entry.ratings
			}
		}
		result[uid] = total
	}
	return result
}

func refreshImpressionScores(ctx context.Context, db *mongo.Database, ids []string, now time.Time) error {
	ids = util.DistinctIDs(ids)
	if len(ids) == 0 {
		return nil
	}
	selected := bson.M{"$in": ids}
	events, err := store.Find[bson.M](ctx, db.Collection("events"), bson.M{
		"$or":       bson.A{bson.M{"creatorUserId": selected}, bson.M{"acceptedMemberUserIds": selected}},
		"generated": bson.M{"$ne": true}, "endAtIso": bson.M{"$lte": util.ISO(now.Add(-2 * time.Hour))},
	}, options.Find().SetProjection(bson.M{"sourceId": 1, "creatorUserId": 1, "acceptedMemberUserIds": 1, "endAtIso": 1, "cancelledAtIso": 1, "status": 1}))
	if err != nil {
		return err
	}
	answers, err := store.Find[bson.M](ctx, db.Collection("feedbackAnswers"), bson.M{
		"$or": bson.A{bson.M{"viewerUserId": selected}, bson.M{"targetUserId": selected}},
	}, options.Find().SetProjection(bson.M{"viewerUserId": 1, "targetUserId": 1, "eventId": 1, "primaryValue": 1}))
	if err != nil {
		return err
	}
	scores := impressionScores(ids, events, answers, now)
	writes := make([]mongo.WriteModel, 0, len(ids))
	for _, uid := range ids {
		writes = append(writes, mongo.NewUpdateOneModel().SetFilter(bson.M{"userId": uid, "impressionScore": bson.M{"$ne": scores[uid]}}).SetUpdate(bson.M{"$set": bson.M{"impressionScore": scores[uid]}}))
	}
	_, err = db.Collection("users").BulkWrite(ctx, writes, options.BulkWrite().SetOrdered(false))
	return err
}

func initializeImpressionScores(ctx context.Context, db *mongo.Database) error {
	cursor, err := db.Collection("users").Find(ctx, bson.M{"impressionScore": bson.M{"$exists": false}}, options.Find().SetProjection(bson.M{"userId": 1}))
	if err != nil {
		return err
	}
	defer cursor.Close(ctx)
	now := time.Now()
	ids := []string{}
	for cursor.Next(ctx) {
		var row bson.M
		if err := cursor.Decode(&row); err != nil {
			return err
		}
		ids = append(ids, text(row, "userId"))
		if len(ids) == 200 {
			if err := refreshImpressionScores(ctx, db, ids, now); err != nil {
				return err
			}
			ids = nil
		}
	}
	if err := cursor.Err(); err != nil {
		return err
	}
	return refreshImpressionScores(ctx, db, ids, now)
}
