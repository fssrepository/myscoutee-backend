package config

import (
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestContentIndexes(t *testing.T) {
	db := testdb.Offline(t)
	want := map[string]int{"countryPartitions": 3, "helpCenterAudit": 3, "ideaPosts": 8, "photoFeedPosts": 3, "photoFeedViews": 1, "contentModerationItems": 3}
	unique := map[string]bool{"country_partition_code": true, "country_partition_key": true, "idea_post_content_lang": true, "feed_viewer_post": true}
	db.Respond = func(name string, cmd bson.M) bson.D {
		collection := cmd["createIndexes"].(string)
		indexes := cmd["indexes"].(bson.A)
		if name != "createIndexes" || len(indexes) != want[collection] {
			t.Fatal(name, cmd)
		}
		delete(want, collection)
		for _, item := range indexes {
			index := item.(bson.M)
			key := index["name"].(string)
			if (index["unique"] == true) != unique[key] || (index["sparse"] == true) != (key == "country_partition_code") {
				t.Fatal(index)
			}
			delete(unique, key)
		}
		return testdb.Written(1)
	}
	if err := EnsureIndexes(t.Context(), db.DB); err != nil || len(want) != 0 || len(unique) != 0 {
		t.Fatal(err, want, unique)
	}
	failed := testdb.Offline(t, testdb.Failure())
	if err := EnsureIndexes(t.Context(), failed.DB); err == nil || len(failed.Commands) != 1 {
		t.Fatal("expected first index failure", err)
	}
}
