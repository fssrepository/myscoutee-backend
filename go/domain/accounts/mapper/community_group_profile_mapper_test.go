package mapper

import (
	"go.mongodb.org/mongo-driver/v2/bson"
	"testing"
)

func TestHomeShortcutsAndImpressionsDoNotRaiseWorkspaceAttention(t *testing.T) {
	user := bson.M{"activities": bson.M{"feedback": 3, "game": 121, "chats": 793}, "impressionScore": 100, "impressions": bson.M{"host": bson.M{"unreadCount": 2}, "member": bson.M{"unreadCount": 1}}}
	if got := Attention(user); got != 3 {
		t.Fatal(got)
	}
}
