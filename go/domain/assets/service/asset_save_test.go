package service

import (
	"context"
	"testing"

	shared "github.com/fssrepository/myscoutee-backend/go/common/dto"
	"github.com/fssrepository/myscoutee-backend/go/domain/assets/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func failAssetCommand(db *testdb.Mock, command, collection string, nth int) {
	respond := db.Respond
	db.Respond = func(cmd string, body bson.M) bson.D {
		if cmd == command && body[cmd] == collection {
			nth--
			if nth == 0 {
				return testdb.Failure()
			}
		}
		return respond(cmd, body)
	}
}

func TestAssetWriteValidation(t *testing.T) {
	ctx := t.Context()
	w := assetWork(nil)
	for _, card := range []*dto.AssetWrite{nil, {Type: "invalid"}} {
		if got, code := w.Upsert(ctx, nil, dto.AssetUpsertRequest{Asset: card}); got != nil || code != 200 {
			t.Fatal(got, code)
		}
	}
	for _, q := range []dto.AssetRequestsSaveRequest{{}, {UserID: "owner"}, {AssetID: "a"}} {
		if got, code := w.SaveRequests(ctx, bson.M{"userId": "owner"}, q); got != nil || code != 200 {
			t.Fatal(got, code)
		}
	}
	if got, code := w.SaveRequests(ctx, nil, dto.AssetRequestsSaveRequest{UserID: "owner", AssetID: "a"}); got != nil || code != 200 {
		t.Fatal(got, code)
	}
	if id, err := assetOwnerID(ctx, testdb.Offline(t, assetRows(bson.M{"accountUserId": "parent"})).DB, nil, "child"); err != nil || id != "parent" {
		t.Fatal(id, err)
	}
}

func TestAssetSaveRequests(t *testing.T) {
	user := bson.M{"userId": "owner"}
	allow, none, fail := accessRule("actorMatchesSubject"), assetRows(), testdb.Failure()
	existing := assetRows(assetWithRequests())
	q := dto.AssetRequestsSaveRequest{UserID: "owner", AssetID: "a"}
	for _, tc := range []struct {
		name  string
		steps []bson.D
		want  int
		card  bool
	}{
		{"missing", []bson.D{none}, 200, false}, {"lookup", []bson.D{fail}, 503, false},
		{"unchanged", []bson.D{existing, none, none}, 200, false}, {"score", []bson.D{existing, allow, none, assetRows(user), fail}, 503, false},
		{"cancel without editing", []bson.D{assetRows(assetWithRequests(borrowRequest("owner", "accepted"))), none, none, none, none, allow, none}, 200, true},
		{"saved", []bson.D{existing, allow, none, none}, 200, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, code := assetWork(assetDB(t, tc.steps...).DB).SaveRequests(t.Context(), user, q)
			if code != tc.want || (got != nil) != tc.card {
				t.Fatal(code, got)
			}
		})
	}
	q.Requests = []*shared.AssetMemberRequest{{ID: new("r"), Booking: &shared.AssetRequestBooking{}}}
	w := assetWork(assetDB(t, existing, none, none).DB)
	w.encodeDocument = failAssetDocument
	if _, code := w.SaveRequests(t.Context(), user, q); code != 400 {
		t.Fatal(code)
	}
	if _, code := assetWork(assetDB(t, existing, none, none, fail).DB).SaveRequests(t.Context(), user, q); code != 503 {
		t.Fatal(code)
	}
	q.UserID = "other"
	if _, code := assetWork(assetDB(t, fail).DB).SaveRequests(t.Context(), user, q); code != 503 {
		t.Fatal(code)
	}
}

func TestAssetUpsert(t *testing.T) {
	user := bson.M{"userId": "owner"}
	allow, none, fail, ok := accessRule("actorMatchesSubject"), assetRows(), testdb.Failure(), testdb.Written(1)
	existing := assetRows(assetWithRequests())
	q := dto.AssetUpsertRequest{UserID: "owner", Asset: &dto.AssetWrite{ID: "a", Type: "Transport"}}
	for _, tc := range []struct {
		name  string
		steps []bson.D
		want  int
		card  bool
	}{
		{"policy", []bson.D{none, fail}, 503, false}, {"create denied", []bson.D{none, none}, 200, false},
		{"owner conflict", []bson.D{assetRows(bson.M{"ownerUserId": "other"}), allow, none}, 409, false},
		{"profiles", []bson.D{none, allow, none, fail}, 503, false}, {"score", []bson.D{none, allow, none, assetRows(user), fail}, 503, false},
		{"persist", []bson.D{none, allow, none, none, testdb.DuplicateKey()}, 409, false},
		{"moderation", []bson.D{none, allow, none, none, ok}, 422, false},
		{"reload", []bson.D{none, allow, none, none, ok, fail}, 503, false},
		{"projection", []bson.D{none, allow, none, none, ok, existing, fail}, 503, false},
		{"notification", []bson.D{none, allow, none, none, ok, existing, none, fail}, 503, false},
		{"affinity", []bson.D{none, allow, none, none, ok, existing, none, none, fail}, 503, false},
		{"refresh", []bson.D{none, allow, none, none}, 503, false},
		{"created", []bson.D{none, allow, none, none}, 200, true}, {"edited", []bson.D{existing, allow, none, none}, 200, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := assetDB(t, tc.steps...)
			w := assetWork(db.DB)
			if tc.name == "moderation" {
				w.Moderate = func(context.Context, *mongo.Database, bson.M) int { return 422 }
			}
			if tc.name == "refresh" {
				w.Refresh = failAssetRefresh
			}
			got, code := w.Upsert(t.Context(), user, q)
			if code != tc.want || (got != nil) != tc.card || got != nil && got.ID != "a" {
				t.Fatal(got, code, len(db.Commands))
			}
		})
	}
	w := assetWork(assetDB(t, none, allow, none, none).DB)
	if card, code := w.saveAsset(t.Context(), user, dto.AssetRequestsSaveRequest{UserID: "owner", AssetID: "a"}, &dto.AssetWrite{}); card != nil || code != 200 {
		t.Fatal(card, code)
	}
}

func TestAssetWritePaymentErrors(t *testing.T) {
	allow, none := accessRule("actorMatchesSubject"), assetRows()
	q := dto.AssetUpsertRequest{UserID: "owner", Asset: &dto.AssetWrite{ID: "a", Type: "Transport", Requests: []*shared.AssetMemberRequest{{ID: new("r"), UserID: new("u"), Status: "accepted", Booking: &shared.AssetRequestBooking{PaymentSessionID: new("session")}}}}}
	for _, uid := range []string{"u", "someoneElse"} {
		db := assetDB(t, none, allow, none, none, assetRows(bson.M{"userId": uid, "sourceId": "a"}))
		failAssetCommand(db, "find", "users", 2)
		card, code := assetWork(db.DB).Upsert(t.Context(), bson.M{"userId": "owner"}, q)
		if card != nil || uid == "u" && code != 503 || uid != "u" && (code != 403 || len(db.Commands) != 5) {
			t.Fatal(code, card, len(db.Commands))
		}
	}
}
