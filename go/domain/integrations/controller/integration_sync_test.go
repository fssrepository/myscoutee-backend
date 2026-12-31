package controller

import (
	"context"
	"testing"

	assetdto "github.com/fssrepository/myscoutee-backend/go/domain/assets/dto"
	campaigns "github.com/fssrepository/myscoutee-backend/go/domain/campaigns/service"
	eventdto "github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
	"github.com/fssrepository/myscoutee-backend/go/domain/integrations/service"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"github.com/fssrepository/myscoutee-base/server/go/common/redis"
	account "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func TestImportBatch(t *testing.T) {
	r := integrationRequest("POST", "", "", "--abc\r\nContent-Disposition: form-data; name=\"request\"\r\n\r\n{")
	r.Header.Set("Content-Type", "multipart/form-data; boundary=abc")
	if _, _, code := parseImport(r); code != 400 {
		t.Fatal(code)
	}
	missingOwner := workspaceSteps("work")
	missingOwner[2] = testdb.Rows("users", bson.M{})
	for _, tc := range []struct {
		kind, body string
		steps      []bson.D
		want       int
	}{
		{"asset", "{", nil, 400}, {"other", "{}", nil, 400},
		{"campaign", "{}", []bson.D{testdb.Failure()}, 503}, {"campaign", "{}", missingOwner, 403},
		{"campaign", "{}", workspaceSteps("work"), 400}, {"asset", "{}", nil, 400}, {"event", "{}", nil, 400},
	} {
		db := testdb.Offline(t, tc.steps...)
		_, code := importBatch(tc.kind, redis.Client{}, nil)(integrationClient(db), integrationRequest("POST", "", "", tc.body))
		if code != tc.want || len(db.Commands) != len(tc.steps) {
			t.Fatal(tc.kind, code, len(db.Commands))
		}
	}
}

func TestImportCreators(t *testing.T) {
	c := integrationClient(testdb.Offline(t))
	item := &service.SyncItem{Title: new("Title"), CapacityTotal: new(int32(4))}
	for _, status := range []int{200, 403} {
		create := assetCreator(t.Context(), c, "owner", func(_ context.Context, user bson.M, req assetdto.AssetUpsertRequest) (*assetdto.Asset, int) {
			if user["userId"] != "owner" || req.Asset.ID != "id" || req.Asset.ImageURL != "image" || req.UserID != "owner" {
				t.Fatal(req)
			}
			if status != 200 {
				return nil, status
			}
			return &assetdto.Asset{ID: "stored"}, status
		})
		if id, code := create(item, "id", new("image")); code != status || (id == "stored") != (code == 200) {
			t.Fatal(id, code)
		}
	}
	for _, result := range []*eventdto.Event{nil, {}, {ID: new("stored")}} {
		create := eventCreator(t.Context(), c, "owner", redis.Client{}, func(_ context.Context, a account.Accounts, user bson.M, _ redis.Client, req *eventdto.EventSyncRequest) (*eventdto.Event, int) {
			if a.DB != c.Accounts.DB || user["userId"] != "owner" || *req.ID != "id" || *req.UserID != "owner" || *req.ImageURL != "image" {
				t.Fatal(req)
			}
			if result == nil {
				return nil, 409
			}
			return result, 200
		})
		if id, code := create(item, "id", new("image")); (id == "stored") != (result != nil && result.ID != nil) || (code == 409) != (result == nil) {
			t.Fatal(id, code)
		}
	}
	for _, image := range []*string{nil, new("image")} {
		create := campaignCreator(t.Context(), c.Accounts.DB, c.Profile, func(_ context.Context, db *mongo.Database, actor bson.M, q campaigns.SaveRequest, id string) int {
			if db != c.Accounts.DB || actor["userId"] != "owner" || id != "id" || q.Title != "Title" || q.Category != "food" || q.Kind != "offer" || (len(q.ImageURLs) > 0) != (image != nil) || image != nil && *q.ImageURLs[0] != *image {
				t.Fatal(q)
			}
			return 200
		})
		item.Kind, item.Category = nil, nil
		if _, code := create(item, "id", image); code != 400 {
			t.Fatal(code)
		}
		item.Kind = new("offer")
		if _, code := create(item, "id", image); code != 400 {
			t.Fatal(code)
		}
		item.Category = new("food")
		if id, code := create(item, "id", image); code != 200 || id != "id" {
			t.Fatal(id, code)
		}
	}
}
