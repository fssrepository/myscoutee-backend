package mapper

import (
	"reflect"
	"testing"

	help "github.com/fssrepository/myscoutee-base/server/go/domain/help/controller"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestIdeaPostDefaultsAndTranslations(t *testing.T) {
	cfg := help.Config{Languages: map[string]string{"en": "English", "de": "German"}}
	for _, id := range []string{" topic-hu ", "topic-de", "topic-es", "topic"} {
		p := IdeaPost(bson.M{"_id": id}, cfg)
		if p["contentKey"] != "topic" || p["title"] != "Untitled idea" || p["published"] != true || p["lang"] != "en" || !reflect.DeepEqual(p["imageUrls"], []string{}) {
			t.Fatalf("%s: %#v", id, p)
		}
	}
	id := bson.NewObjectID()
	p := IdeaPost(bson.M{"_id": id, "contentKey": "custom", "lang": "de", "title": " Thema ", "imageUrls": bson.A{"a", " a ", "b"}, "published": false}, cfg)
	if p["id"] != id.Hex() || p["contentKey"] != "custom" || p["languageLabel"] != "German" || p["title"] != "Thema" || p["published"] != false || !reflect.DeepEqual(p["imageUrls"], []string{"a", "b"}) {
		t.Fatal(p)
	}
}

func TestFeedPostDistanceAndModeration(t *testing.T) {
	p := FeedPost(bson.M{"_id": "a", "distanceMeters": 2500.0, "moderationStatus": "accepted"}, "seen", bson.M{"seen": 3})
	if p["id"] != "a" || p["distanceKm"] != 2.5 || p["moderationStatus"] != "seen" || p["feedCounters"].(bson.M)["seen"] != 3 {
		t.Fatal(p)
	}
}
