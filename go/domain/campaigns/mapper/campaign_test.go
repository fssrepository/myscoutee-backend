package mapper

import (
	ratings "github.com/fssrepository/myscoutee-backend/go/domain/affinity/service"
	"go.mongodb.org/mongo-driver/v2/bson"
	"testing"
)

func TestCampaignItemProjectsOnlyPublicAttachmentFields(t *testing.T) {
	id := bson.NewObjectID()
	row := bson.M{"_id": id, "attachments": bson.A{"bad", bson.M{"url": "file", "internal": true}}}
	item := Item(row, bson.M{"images": bson.A{"first", "second"}}, nil, ratings.CampaignRating{})
	files := item["attachments"].([]bson.M)
	if item["id"] != id.Hex() || item["ownerAvatarUrl"] != "first" || len(files) != 1 || files[0]["url"] != "file" || files[0]["internal"] != nil {
		t.Fatal(item)
	}
	item = Item(bson.M{"_id": "plain"}, nil, nil, ratings.CampaignRating{})
	if item["id"] != "plain" || item["ownerAvatarUrl"] != nil || len(item["attachments"].([]bson.M)) != 0 {
		t.Fatal(item)
	}
}
