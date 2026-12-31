package service

import (
	shared "github.com/fssrepository/myscoutee-backend/go/common/dto"
	"github.com/fssrepository/myscoutee-backend/go/domain/assets/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"slices"
	"testing"
)

func TestAssetReplacement(t *testing.T) {
	user := bson.M{"userId": "owner"}
	q := dto.AssetReplaceRequest{UserID: "owner"}
	for _, u := range []bson.M{nil, {"accountUserId": "owner"}, {"userId": "other"}} {
		if _, code := assetWork(nil).Replace(t.Context(), u, q); code != 403 {
			t.Fatal(code)
		}
	}
	allow, none, fail, ok := accessRule("actorMatchesSubject"), assetRows(), testdb.Failure(), testdb.Written(1)
	card := &dto.AssetWrite{ID: "a", Type: "Transport"}
	cards := []*dto.AssetWrite{card}
	current := assetRows(assetWithRequests())
	broken := &dto.AssetWrite{ID: "b", Type: "Supplies", Requests: []*shared.AssetMemberRequest{{ID: new("id"), Booking: &shared.AssetRequestBooking{}}}}
	for _, tc := range []struct {
		name  string
		steps []bson.D
		cards []*dto.AssetWrite
		want  int
	}{
		{"policy error", []bson.D{fail}, nil, 503}, {"denied", []bson.D{none}, nil, 403}, {"assets", []bson.D{allow, none, fail}, nil, 503},
		{"profiles", []bson.D{allow, none, current, fail}, nil, 503}, {"duplicate", []bson.D{allow, none, current, none}, []*dto.AssetWrite{card, card}, 409},
		{"encoding", []bson.D{allow, none, current, none}, []*dto.AssetWrite{broken}, 503},
		{"unique check", []bson.D{allow, none, none, none, fail}, cards, 503}, {"id taken", []bson.D{allow, none, none, none, current}, cards, 409},
		{"insert", []bson.D{allow, none, none, none, none, fail}, cards, 503}, {"projection", []bson.D{allow, none, current, none, ok, fail}, cards, 503},
		{"affinity", []bson.D{allow, none, current, none, ok, none, fail}, cards, 503}, {"trash", []bson.D{allow, none, current, none, fail}, nil, 503},
		{"refresh", []bson.D{allow, none, none, none}, nil, 503}, {"new", []bson.D{allow, none, none, none}, cards, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := assetWork(assetDB(t, tc.steps...).DB)
			if tc.name == "encoding" {
				w.encodeDocument = failAssetDocument
			}
			if tc.name == "refresh" {
				w.Refresh = failAssetRefresh
			}
			q.Assets = tc.cards
			if _, code := w.Replace(t.Context(), user, q); code != tc.want {
				t.Fatal(code)
			}
		})
	}
	rows := assetRows(assetWithRequests(), bson.M{"assetId": "gone", "ownerUserId": "owner"}, bson.M{"assetId": "trashed", "status": "T"})
	q.Assets = []*dto.AssetWrite{nil, {}, card}
	got, code := assetWork(assetDB(t, allow, none, rows, none).DB).Replace(t.Context(), user, q)
	if code != 200 || !slices.Equal(got, []string{"gone"}) {
		t.Fatal(got, code)
	}
}
