package measurement

import (
	"go.mongodb.org/mongo-driver/v2/bson"
	"testing"
)

func TestMessageEvidenceRequiresLiveMessageWithSender(t *testing.T) {
	s := Messages(bson.M{"$gte": "start"})
	if s.Collection != "chatMessages" || s.User != "$senderAvatar.id" || s.Filter["sentAtIso"].(bson.M)["$gte"] != "start" || s.Filter["senderAvatar.id"].(bson.M)["$ne"] != "" || s.Filter["deletedAtIso"].(bson.M)["$in"] == nil || s.Timestamp != "$sentAtIso" {
		t.Fatal(s)
	}
}
