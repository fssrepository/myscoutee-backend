package service

import (
	"github.com/fssrepository/myscoutee-backend/go/domain/assets/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"slices"
	"testing"
)

func TestAssetBlocksBeforePaging(t *testing.T) {
	user := bson.M{"userId": "viewer", "blockedUserIds": bson.A{"out"}}
	distinct := bson.D{{Key: "ok", Value: 1}, {Key: "values", Value: bson.A{"in"}}}
	for _, workspace := range []bool{false, true} {
		actor := user
		replies := []bson.D{distinct, testdb.Rows("friendships")}
		if workspace {
			actor = bson.M{"userId": "other-profile", "accountUserId": "viewer"}
			replies = append([]bson.D{testdb.Rows("users", user)}, replies...)
		}
		db := testdb.Offline(t, replies...)
		filter, _, err := visibleAssetQuery(t.Context(), db.DB, actor, dto.AssetExploreQuery{Type: "Supplies"})
		if err != nil {
			t.Fatal(err)
		}
		excluded := filter["ownerUserId"].(bson.M)["$nin"].([]string)
		if !slices.Equal(excluded, []string{"in", "out", "viewer"}) {
			t.Fatal(filter)
		}
		if db.Commands[len(replies)-2].Lookup("query", "blockedUserIds").StringValue() != "viewer" {
			t.Fatal(db.Commands)
		}
	}
}

func TestAssetBlocksDirectAccessAndBooking(t *testing.T) {
	asset := bson.M{"assetId": "asset", "ownerUserId": "owner", "status": "A", "visibility": "Public"}
	viewer := bson.M{"userId": "viewer"}
	members := testdb.Rows("activityMembers")
	users := testdb.Rows("users", viewer, bson.M{"userId": "owner", "blockedUserIds": bson.A{"viewer"}})
	db := testdb.Offline(t, testdb.Rows("assets", asset), members, users)
	if detail, err := AssetDetail(t.Context(), db.DB, viewer, "asset", "", ""); err != nil || detail != nil {
		t.Fatal(detail, err)
	}
	db = testdb.Offline(t, members, users)
	patch := bson.M{"requests": bson.A{bson.M{"id": "new", "requestKind": "borrow", "status": "pending", "userId": "viewer"}}}
	if ok, err := allowRequestChanges(t.Context(), db.DB, viewer, asset, patch, false); err != nil || ok {
		t.Fatal(ok, err)
	}
	if len(db.Commands) != 2 || db.Commands[1].Lookup("projection", "blockedUserIds").AsInt64() != 1 {
		t.Fatal(db.Commands)
	}
}

func TestAssetPageSortPreservesTieBreakers(t *testing.T) {
	for order, key := range map[string]string{"": "assetExploreAvailability", "lowest-price": "assetExplorePrice", "fewest-policies": "assetExplorePolicyCount"} {
		pipeline := assetExplorePipeline(bson.M{}, dto.AssetExploreQuery{Order: order}, 20, 10)
		items := pipeline[len(pipeline)-1][0].Value.(bson.M)["items"].(bson.A)
		sort := items[1].(bson.M)["$sort"].(bson.D)
		if sort[0].Key != key || sort[len(sort)-1].Key != "assetId" || items[2].(bson.M)["$skip"] != 20 || items[3].(bson.M)["$limit"] != 10 {
			t.Fatal(order, items)
		}
	}
}
