package service

import (
	"github.com/fssrepository/myscoutee-backend/go/domain/assets/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"slices"
	"testing"
)

func TestAssetSuccessors(t *testing.T) {
	asset := assetWithRequests(borrowRequest("owner", "accepted"), borrowRequest("u", "accepted"), borrowRequest("v", "pending"))
	managers := assetRows(bson.M{"userId": "owner"}, bson.M{"userId": "pending"}, bson.M{"userId": "m", "role": "Manager", "status": "accepted"}, bson.M{"userId": "admin", "role": "Admin", "status": "A"}, bson.M{"userId": "other", "status": "accepted"})
	profiles := assetRows(bson.M{"userId": "u"}, bson.M{"userId": "admin"}, bson.M{"userId": "m", "status": "I"})
	s, err := assetSuccessors(t.Context(), testdb.Offline(t, managers, profiles).DB, asset)
	if err != nil || !s.managers || !slices.Equal(s.ids, []string{"admin"}) || s.ownerMember == nil {
		t.Fatal(s, err)
	}
	if n := s.notice(asset, "owner", "now", false); n == nil || n.RecipientScope != "asset-active-managers" {
		t.Fatal(n)
	}
	if s.notice(asset, "admin", "now", true) != nil {
		t.Fatal("self notice")
	}
	s, err = assetSuccessors(t.Context(), testdb.Offline(t, assetRows(), profiles).DB, asset)
	if err != nil || s.managers || !slices.Equal(s.ids, []string{"u"}) {
		t.Fatal(s, err)
	}
	if n := s.notice(asset, "owner", "now", false); n == nil || n.RecipientScope != "asset-members" {
		t.Fatal(n)
	}
	s.ids = append(s.ids, "other")
	if n := s.notice(asset, "u", "now", true); n == nil || n.Type != "asset-takeover" || !slices.Equal(n.RecipientUserIDs, []string{"other"}) {
		t.Fatal(n)
	}
}

func TestLeaveAssetOwnership(t *testing.T) {
	user := bson.M{"userId": "owner"}
	q := dto.AssetDeleteRequest{UserID: "owner", AssetID: "a"}
	allow, none, fail, ok := accessRule("actorMatchesSubject"), assetRows(), testdb.Failure(), testdb.Written(1)
	asset := assetRows(assetWithRequests())
	full := assetWithRequests()
	full["lifecycleWork"] = make(bson.A, 32)
	for _, tc := range []struct {
		name  string
		steps []bson.D
		want  int
		card  bool
	}{
		{"missing", []bson.D{none}, 200, false}, {"suppressed", []bson.D{assetRows(bson.M{"status": "T"})}, 200, false},
		{"members", []bson.D{asset, fail}, 503, false}, {"profiles", []bson.D{asset, none, fail}, 503, false},
		{"queue full", []bson.D{assetRows(full)}, 503, false}, {"write", []bson.D{asset, none, none, fail}, 503, false},
		{"concurrent", []bson.D{asset, none, none, testdb.Written(0)}, 200, false},
		{"owner removal", []bson.D{asset, assetRows(user), none, ok, fail}, 503, false},
		{"projection", []bson.D{asset, none, none, ok, fail}, 503, false},
		{"assignments", []bson.D{asset, none, none, ok, none, fail}, 503, false},
		{"delivery", []bson.D{asset, none, none, ok, none, none, fail}, 503, false},
		{"no successor", []bson.D{asset}, 200, true},
		{"with successor", []bson.D{assetRows(assetWithRequests(bson.M{"id": "me", "userId": "owner"}, bson.M{"id": "r", "userId": "u", "status": "accepted"})), assetRows(user), assetRows(bson.M{"userId": "u"})}, 200, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := assetDB(t, append([]bson.D{allow, none}, tc.steps...)...)
			got, code := assetWork(db.DB).LeaveOwnership(t.Context(), user, q)
			if code != tc.want || (got != nil) != tc.card {
				t.Fatal(code, got, len(db.Commands))
			}
			if got != nil {
				patch := db.Commands[5].Lookup("updates", "0", "u", "$set").Document()
				if patch.Lookup("status").StringValue() != "UR" || tc.name == "with successor" && patch.Lookup("requests", "0", "userId").StringValue() != "u" {
					t.Fatal(patch)
				}
			}
		})
	}
}

func TestTakeOverAssetOwnership(t *testing.T) {
	user := bson.M{"userId": "u"}
	q := dto.AssetDeleteRequest{UserID: "u", AssetID: "a"}
	for _, u := range []bson.M{nil, {"accountUserId": "u"}, {"userId": "v"}} {
		if _, code := assetWork(nil).TakeOver(t.Context(), u, q); code != 403 {
			t.Fatal(code)
		}
	}
	if _, code := assetWork(nil).TakeOver(t.Context(), user, dto.AssetDeleteRequest{}); code != 403 {
		t.Fatal(code)
	}
	allow, none, fail := accessRule("actorCanTakeOverAsset"), assetRows(), testdb.Failure()
	released := func(status string, full bool) bson.D {
		a := assetWithRequests(borrowRequest("u", "accepted"))
		a["ownerReleasedAtIso"] = "then"
		a["status"] = "UR"
		a["statusBeforeSuppression"] = status
		if full {
			a["lifecycleWork"] = make(bson.A, 32)
		}
		return assetRows(a)
	}
	asset, profiles := released("", false), assetRows(user)
	for _, tc := range []struct {
		name  string
		steps []bson.D
		want  int
		card  bool
	}{
		{"lookup", []bson.D{fail}, 503, false}, {"missing", []bson.D{none}, 403, false}, {"active", []bson.D{assetRows(assetWithRequests())}, 403, false},
		{"not released", []bson.D{assetRows(bson.M{"status": "UR"})}, 403, false},
		{"members", []bson.D{asset, fail}, 503, false}, {"not candidate", []bson.D{asset, none, none}, 403, false},
		{"policy error", []bson.D{asset, none, profiles, fail}, 503, false}, {"denied", []bson.D{asset, none, profiles, none}, 403, false},
		{"score", []bson.D{asset, none, profiles, allow, none, fail}, 503, false},
		{"queue full", []bson.D{released("T", true), none, profiles, allow, none}, 503, false},
		{"write", []bson.D{asset, none, profiles, allow, none, none, fail}, 503, false},
		{"conflict", []bson.D{asset, none, profiles, allow, none, none, testdb.Written(0)}, 200, false},
		{"delivery", []bson.D{asset, none, profiles, allow, none, none, testdb.Written(1), fail}, 503, false},
		{"restore", []bson.D{released("A", false), none, profiles, allow, none}, 200, true},
		{"fallback", []bson.D{released("T", false), none, profiles, allow, none}, 200, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := assetDB(t, tc.steps...)
			got, code := assetWork(db.DB).TakeOver(t.Context(), user, q)
			if code != tc.want || (got != nil) != tc.card {
				t.Fatal(code, got, len(db.Commands))
			}
			if got != nil {
				patch := db.Commands[6].Lookup("updates", "0", "u", "$set").Document()
				if patch.Lookup("ownerUserId").StringValue() != "u" || patch.Lookup("status").StringValue() != "A" {
					t.Fatal(patch)
				}
			}
		})
	}
}
