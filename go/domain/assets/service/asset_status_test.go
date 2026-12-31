package service

import (
	"context"
	"errors"
	"github.com/fssrepository/myscoutee-backend/go/domain/assets/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"slices"
	"testing"
)

func failAssetRefresh(context.Context, *mongo.Database, string) error {
	return errors.New("owner refresh")
}
func TestAssetAvailability(t *testing.T) {
	ctx := t.Context()
	none, fail := assetRows(), testdb.Failure()
	for _, steps := range [][]bson.D{{fail}, {none, fail}} {
		if _, err := availabilityNotification(ctx, testdb.Offline(t, steps...).DB, assetWithRequests(), "owner", false); err == nil {
			t.Fatal("missing error")
		}
	}
	managers := assetRows(bson.M{"userId": "active"}, bson.M{"userId": "blocked"})
	asset := assetWithRequests(bson.M{}, borrowRequest("u", "pending"), borrowRequest("owner", "accepted"), borrowRequest("v", "D"))
	for _, restore := range []bool{false, true} {
		db := testdb.Offline(t, managers, none, assetRows(bson.M{"userId": "active"}, bson.M{"userId": "blocked", "status": "B"}))
		n, err := availabilityNotification(ctx, db.DB, asset, "owner", restore)
		if err != nil || n == nil || !slices.Equal(n.RecipientUserIDs, []string{"u", "active"}) || (n.Type == "asset-restored") != restore {
			t.Fatal(n, err)
		}
	}
	if _, code := changedAssetCard(ctx, testdb.Offline(t, fail).DB, asset, "owner"); code != 503 {
		t.Fatal(code)
	}
	if _, code := changedAssetCard(ctx, nil, bson.M{"pricing": bson.M{"basePrice": "bad"}}, "owner"); code != 503 {
		t.Fatal(code)
	}
}

func TestAssetOwnerStatus(t *testing.T) {
	user := bson.M{"userId": "owner"}
	q := dto.AssetDeleteRequest{UserID: "owner", AssetID: "a"}
	for _, tc := range []struct {
		user bson.M
		q    dto.AssetDeleteRequest
	}{
		{nil, q}, {bson.M{"accountUserId": "owner"}, q}, {user, dto.AssetDeleteRequest{}}, {user, dto.AssetDeleteRequest{AssetID: "a"}},
	} {
		if _, _, code := assetWork(nil).ChangeStatus(t.Context(), tc.user, tc.q, false); code != 403 {
			t.Fatal(code)
		}
	}
	allow, none, fail := accessRule("actorMatchesSubject"), assetRows(), testdb.Failure()
	active := assetRows(assetWithRequests())
	trashed := assetWithRequests()
	trashed["status"] = "T"
	full := assetWithRequests()
	full["lifecycleWork"] = make(bson.A, 32)
	for _, tc := range []struct {
		name             string
		steps            []bson.D
		restore, changed bool
		want             int
	}{
		{"policy error", []bson.D{fail}, false, false, 503}, {"denied", []bson.D{none}, false, false, 403},
		{"lookup", []bson.D{allow, none, fail}, false, false, 503}, {"missing", []bson.D{allow, none, none}, false, false, 200},
		{"released", []bson.D{allow, none, assetRows(bson.M{"ownerReleasedAtIso": "then"})}, false, false, 200},
		{"already active", []bson.D{allow, none, active}, true, false, 200}, {"trash", []bson.D{allow, none, active}, false, true, 200},
		{"restore", []bson.D{allow, none, assetRows(trashed)}, true, true, 200}, {"profile", []bson.D{allow, none, assetRows(trashed), fail}, true, false, 503},
		{"score", []bson.D{allow, none, assetRows(trashed), assetRows(user), fail}, true, false, 503},
		{"notice", []bson.D{allow, none, active, fail}, false, false, 503}, {"queue full", []bson.D{allow, none, assetRows(full)}, false, false, 503},
		{"write", []bson.D{allow, none, active, none, none, none, fail}, false, false, 503},
		{"conflict", []bson.D{allow, none, active, none, none, none, testdb.Written(0)}, false, false, 409},
		{"delivery", []bson.D{allow, none, active, none, none, none, testdb.Written(1), fail}, false, false, 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := assetDB(t, tc.steps...)
			card, changed, code := assetWork(db.DB).ChangeStatus(t.Context(), user, q, tc.restore)
			if code != tc.want || changed != tc.changed || (card != nil) != (changed && tc.restore) {
				t.Fatal(code, card, changed, len(db.Commands))
			}
			if changed && tc.restore && card.ID != "a" {
				t.Fatal(card)
			}
		})
	}
}
