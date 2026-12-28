package service

import (
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestPromotionalEmailPublicGameRule(t *testing.T) {
	user := bson.M{"profileStatus": "public", "gameSettings": bson.M{"enabled": false}}
	rule := bson.M{"requirePublicProfile": true}
	if qualifies(user, rule, time.Time{}) || !qualifies(user, nil, time.Time{}) {
		t.Fatal("Game off must only affect the public audience")
	}
	delete(user, "gameSettings")
	if !qualifies(user, rule, time.Time{}) {
		t.Fatal("new public profile missing")
	}
}
