package service

import (
	"github.com/fssrepository/myscoutee-backend/go/domain/content/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"testing"
)

func TestPhotoFeedBlocksBeforeSeenDistanceAndCount(t *testing.T) {
	if _, code := SaveFeedSeen(t.Context(), nil, bson.M{}, []string{"invalid"}, 50); code != 400 {
		t.Fatal(code)
	}
	viewer := bson.M{"userId": "me", "blockedUserIds": bson.A{"out"}, "locationCoordinates": bson.M{"latitude": 1.0, "longitude": 2.0}}
	posts := testdb.Rows("photoFeedPosts")
	db := testdb.Offline(t, bson.D{{Key: "ok", Value: 1}, {Key: "values", Value: bson.A{"in"}}}, posts, posts, posts)
	q := dto.FeedSync{Status: "public", SeenPostIDs: []string{"12345678-0000-0000-0000-000000000000"}}
	if _, code := FeedPage(t.Context(), db.DB, viewer, q, true); code != 200 || len(db.Commands) != 4 {
		t.Fatal(code, db.Commands)
	}
	for _, filter := range []bson.RawValue{db.Commands[1].Lookup("filter"), db.Commands[2].Lookup("pipeline", "0", "$geoNear", "query"), db.Commands[3].Lookup("pipeline", "0", "$match")} {
		excluded := filter.Document().Lookup("creatorUserId", "$nin").Array()
		if excluded.Index(0).StringValue() != "in" || excluded.Index(1).StringValue() != "out" || excluded.Index(2).StringValue() != "me" {
			t.Fatal(filter)
		}
	}
	db = testdb.Offline(t, posts)
	if _, code := FeedPage(t.Context(), db.DB, viewer, dto.FeedSync{Status: "accepted"}, false); code != 200 || len(db.Commands) != 1 {
		t.Fatal(code, db.Commands)
	}
}
