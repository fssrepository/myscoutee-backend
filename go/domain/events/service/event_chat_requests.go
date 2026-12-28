package service

import (
	"context"
	"strconv"
	"time"

	"github.com/fssrepository/myscoutee-base/server/go/common/util"
	"github.com/fssrepository/myscoutee-base/server/go/domain/chat/document"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func eventRequestID(id, user string) string {
	return "event:" + strconv.Itoa(util.Length(id)) + ":" + id + user
}

// Event invitations have their own key, even if the same two users already have a private chat.
func writeEventRequests(ctx context.Context, db *mongo.Database, event bson.M, users []string, actor, now string) error {
	id := memberText(event, "sourceId")
	if id == "" || actor == "" || event["generated"] == true || event["status"] == "DR" || memberText(event, "cancelledAtIso") != "" {
		return nil
	}
	writes := []mongo.WriteModel{}
	for _, uid := range util.DistinctIDs(users) {
		if uid == actor {
			continue
		}
		row := bson.M{"eventId": id, "leftUserId": actor, "rightUserId": uid, "requestedBy": actor, "requestedAtIso": now,
			"message": memberText(event, "title"), "status": "pending", "decidedAtIso": nil, "expiresAtIso": memberText(event, "endAtIso")}
		writes = append(writes, mongo.NewUpdateOneModel().SetFilter(bson.M{"_id": eventRequestID(id, uid)}).SetUpdate(bson.M{"$set": row, "$inc": bson.M{"version": 1}}).SetUpsert(true))
	}
	if len(writes) == 0 {
		return nil
	}
	_, err := db.Collection(document.ChatAccessCollection).BulkWrite(ctx, writes)
	return err
}

func decideEventRequest(ctx context.Context, db *mongo.Database, id, user, status string) error {
	filter := bson.M{"eventId": id, "status": "pending"}
	if user != "" {
		filter["_id"] = eventRequestID(id, user)
	}
	_, err := db.Collection(document.ChatAccessCollection).UpdateMany(ctx, filter, bson.M{"$set": bson.M{"status": status, "decidedAtIso": util.ISO(time.Now())}, "$inc": bson.M{"version": 1}})
	return err
}
