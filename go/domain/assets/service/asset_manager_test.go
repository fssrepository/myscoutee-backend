package service

import (
	"errors"
	"github.com/fssrepository/myscoutee-backend/go/domain/assets/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"testing"
)

func TestAssetManagerProfile(t *testing.T) {
	asset := assetWithRequests()
	allow, empty, fail := accessRule("actorCanManageAsset"), assetRows(), testdb.Failure()
	profile := bson.M{"userId": "child", "accountUserId": "parent"}
	owner := assetRows(bson.M{"userId": "parent"})
	manager := func(uid string) bson.M {
		return bson.M{"ownerId": "a", "userId": uid, "role": "Manager", "status": "accepted"}
	}
	grants := assetRows(manager("parent"), manager("child"))
	for _, tc := range []struct {
		steps        []bson.D
		want, failed bool
	}{
		{[]bson.D{grants, owner, fail}, false, true}, {[]bson.D{grants, owner, empty}, false, false},
		{[]bson.D{assetRows(manager("parent")), owner, allow, empty}, false, false},
		{[]bson.D{grants, owner, allow, empty, allow, empty}, true, false},
	} {
		ok, err := managerAllowed(t.Context(), testdb.Offline(t, tc.steps...).DB, profile, asset)
		if ok != tc.want || (err != nil) != tc.failed {
			t.Fatal(tc, ok, err)
		}
	}
	profile["status"] = "D"
	if ok, err := managerAllowed(t.Context(), assetDB(t, grants, owner, allow, empty).DB, profile, asset); ok || err != nil {
		t.Fatal(ok, err)
	}
}

func TestChangeManagerGuards(t *testing.T) {
	user := bson.M{"userId": "owner"}
	q := dto.AssetMakeManagerRequest{AssetID: "a", UserID: "owner", TargetUserID: "u"}
	for _, request := range []dto.AssetMakeManagerRequest{{}, {AssetID: "a"}} {
		if _, code := ChangeAssetManager(t.Context(), nil, user, request, false, nil); code != 403 {
			t.Fatal(code)
		}
	}
	if _, code := ChangeAssetManager(t.Context(), nil, nil, q, false, nil); code != 403 {
		t.Fatal(code)
	}
	empty, fail := assetRows(), testdb.Failure()
	current := assetRows(assetWithRequests())
	for _, tc := range []struct {
		steps []bson.D
		want  int
	}{
		{[]bson.D{fail}, 503}, {[]bson.D{empty}, 403}, {[]bson.D{current, fail}, 503}, {[]bson.D{current, empty, empty}, 403},
	} {
		if _, code := ChangeAssetManager(t.Context(), testdb.Offline(t, tc.steps...).DB, user, q, false, nil); code != tc.want {
			t.Fatal(code)
		}
	}
	u := bson.M{"userId": "other"}
	roles := assetRows(bson.M{"ownerId": "a", "userId": "other", "status": "accepted", "role": "Admin"})
	for _, target := range []string{"", "other", "owner", "u", "granted"} {
		db := assetDB(t, current, roles, assetRows(u), accessRule("actorCanManageAsset"), empty, assetRows(bson.M{"status": "accepted", "role": "Admin", "managerGrantedByUserId": "someone"}))
		q.UserID = "other"
		q.TargetUserID = target
		if card, code := ChangeAssetManager(t.Context(), db.DB, u, q, target == "u", nil); code != 200 || card != nil {
			t.Fatal(target, card, code)
		}
	}
	q.TargetUserID = "u"
	db := assetDB(t, current, roles, assetRows(u), accessRule("actorCanManageAsset"), empty, assetRows(bson.M{"status": "accepted", "role": "Admin", "managerGrantedByUserId": "other"}), fail)
	if _, code := ChangeAssetManager(t.Context(), db.DB, u, q, true, nil); code != 503 {
		t.Fatal(code)
	}

}

func TestChangeAssetManager(t *testing.T) {
	user, target := bson.M{"userId": "owner"}, bson.M{"userId": "u"}
	q := dto.AssetMakeManagerRequest{AssetID: "a", UserID: "owner", TargetUserID: "u"}
	allow, none, fail, ok, conflict := accessRule("actorCanManageAsset"), assetRows(), testdb.Failure(), testdb.Written(1), testdb.Written(0)
	active := assetRows(target)
	member := assetRows(bson.M{"role": "Member", "status": "accepted"})
	manager := assetRows(bson.M{"role": "Manager", "status": "accepted"})
	for _, tc := range []struct {
		name   string
		revoke bool
		steps  []bson.D
		want   int
		card   bool
	}{
		{"lookup", false, []bson.D{fail}, 503, false}, {"not manager", true, []bson.D{member}, 200, false}, {"profiles", false, []bson.D{member, fail}, 503, false},
		{"unknown", false, []bson.D{assetRows(bson.M{"status": "deleted"}), active}, 200, false}, {"inactive", false, []bson.D{member, none}, 200, false},
		{"score", false, []bson.D{member, assetRows(user, target), fail}, 503, false},
		{"write", false, []bson.D{member, active, fail}, 503, false}, {"concurrent", false, []bson.D{member, active, conflict}, 200, false},
		{"role", true, []bson.D{manager, active, ok, fail}, 503, false}, {"rollback error", false, []bson.D{member, active, ok, conflict, fail}, 503, false},
		{"rollback", false, []bson.D{member, active, ok, conflict, ok}, 409, false},
		{"projection", false, []bson.D{member, active, ok, ok, fail}, 503, false}, {"affinity", true, []bson.D{manager, active, ok, ok, none, ok, fail}, 503, false},
		{"audience", false, []bson.D{member, active}, 503, false}, {"notification", false, []bson.D{member, active}, 503, false},
		{"bad pricing", false, []bson.D{member, active}, 503, false}, {"promote", false, []bson.D{none, active}, 200, true},
		{"revoke", true, []bson.D{manager, active}, 200, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := assetWithRequests(bson.M{"id": "gone", "userId": "u", "status": "D"}, bson.M{"id": "other", "userId": "z"})
			a["version"] = int64(0)
			if tc.name == "promote" || tc.revoke {
				a["requests"] = append(a["requests"].(bson.A), bson.M{"id": "active", "userId": "u"})
			}
			if tc.name == "bad pricing" {
				a["pricing"] = bson.M{"basePrice": "bad"}
			}
			db := assetDB(t, append([]bson.D{assetRows(a), none, assetRows(user), allow, none}, tc.steps...)...)
			out := &assetDelivery{}
			if tc.name == "audience" {
				failAssetCommand(db, "find", "activityMembers", 3)
			}
			if tc.name == "notification" {
				out.err = errors.New("offline")
			}
			got, code := ChangeAssetManager(t.Context(), db.DB, user, q, tc.revoke, out)
			if code != tc.want || (got != nil) != tc.card || got != nil && len(out.sent) != 1 {
				t.Fatal(code, got, len(db.Commands))
			}
			if tc.name == "rollback" {
				restore := db.Commands[9].Lookup("updates", "0").Document()
				if restore.Lookup("q", "version").AsInt64() != 1 || restore.Lookup("u", "$set", "requests", "0", "id").StringValue() != "gone" || restore.Lookup("u", "$unset", "updatedUser").Type == 0 {
					t.Fatal(restore)
				}
			}
		})
	}
}
