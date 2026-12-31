package service

import (
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"testing"
)

func TestAssetManagerWrites(t *testing.T) {
	ctx := t.Context()
	ok, fail, none, miss := testdb.Written(1), testdb.Failure(), eventRows(), testdb.Written(0)
	current := bson.M{"_id": "a", "managerGrantedByUserId": "old", "status": "pending"}
	for _, tc := range []struct {
		prev        bson.M
		result      bson.D
		fail, saved bool
	}{
		{nil, ok, false, true}, {nil, testdb.DuplicateKey(), false, false}, {nil, fail, true, false},
		{current, ok, false, true}, {current, fail, true, false}, {current, miss, false, false},
	} {
		db := testdb.Offline(t, tc.result)
		row, err := PromoteAssetMember(ctx, db.DB, tc.prev, "a", "u", "actor", "now")
		if (err != nil) != tc.fail || (row != nil) != tc.saved || tc.saved && (row["role"] != "Manager" || row["managerGrantedByUserId"] != "actor") {
			t.Fatal(tc, row, err)
		}
	}
	db := testdb.Offline(t, ok)
	if deleted, err := DeleteAssetMember(ctx, db.DB, current); !deleted || err != nil || db.Commands[0].Lookup("deletes", "0", "q", "managerGrantedByUserId").StringValue() != "old" {
		t.Fatal(deleted, err, db.Commands)
	}
	assignments := bson.M{"assetAssignmentIds": bson.M{"car": bson.A{"a"}}, "assetOwnerUserId": "host"}
	explicit := bson.M{"assetSettingsByType": bson.M{"car": bson.M{"a": bson.M{"addedByUserId": "manager"}}}}
	for _, tc := range []struct {
		reply bson.D
		want  string
		fail  bool
	}{
		{fail, "", true}, {none, "", false}, {eventRows(assignments), "", false}, {eventRows(assignments, explicit), "manager", false},
	} {
		id, err := ScopedAssetManager(ctx, testdb.Offline(t, tc.reply).DB, "a", "e", "s")
		if (err != nil) != tc.fail || id != tc.want {
			t.Fatal(id, err)
		}
	}
}

func TestAssetRoster(t *testing.T) {
	fail, empty := testdb.Failure(), eventRows()
	asset := bson.M{"ownerUserId": "owner", "requests": bson.A{bson.M{}, bson.M{"userId": "owner"}, bson.M{"userId": "admin"}, bson.M{"userId": "invite", "status": "pending"}, bson.M{"userId": "borrow", "status": "pending", "requestKind": "borrow"}, bson.M{"userId": "former"}, bson.M{"userId": "member"}, bson.M{"userId": "new"}}}
	stored := []bson.M{
		{"userId": "owner", "organizerOnly": true},
		{"userId": "admin", "role": "Admin", "updatedDate": "2025-01-02T00:00:00Z", "managerGrantedByUserId": "u"},
		{"userId": "admin", "role": "Member", "updatedDate": "2025-01-01T00:00:00Z"},
		{"userId": "former", "role": "Admin", "status": "pending"},
		{"userId": "member", "role": "Admin"}, {"userId": "member", "role": "Member"},
	}
	manager := func(uid string) bson.D {
		return eventRows(bson.M{}, bson.M{"assetSettingsByType": bson.M{"car": bson.M{}}, "assetOwnerUserId": "x", "assetAssignmentIds": bson.M{"car": bson.A{"b"}}}, bson.M{"assetOwnerUserId": uid, "assetAssignmentIds": bson.M{"car": bson.A{"a"}}})
	}
	for _, tc := range []struct {
		name, event, request string
		pending              bool
		steps                []bson.D
		fail                 bool
		size                 int
	}{
		{"lookup", "e", "", false, []bson.D{fail}, true, 0},
		{"empty", ":slot:x", "", false, []bson.D{empty}, false, 0},
		{"decode", "e:slot:x:s:y", "", false, []bson.D{eventRows(asset)}, true, 0},
		{"manager", "e", "", false, []bson.D{eventRows(asset), fail}, true, 0},
		{"no owner", "e", "", false, []bson.D{eventRows(bson.M{}), empty}, false, 0},
		{"released", "e", "", false, []bson.D{eventRows(bson.M{"ownerUserId": "owner", "ownerReleasedAtIso": "then"}), manager("owner")}, false, 0},
		{"different", "e", "", false, []bson.D{eventRows(asset), manager("new")}, false, 6},
		{"pending", "e", "", true, []bson.D{eventRows(bson.M{"ownerUserId": "owner"}), manager("owner")}, false, 0},
		{"single", "e", "r", false, []bson.D{eventRows(bson.M{"ownerUserId": "owner"}), manager("owner")}, false, 0},
		{"all", "e:slot:x", "", false, []bson.D{eventRows(asset), manager("owner")}, false, 7},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			source := db.DB
			if tc.name == "decode" {
				source = invalidEventDB(db, 0)
			}
			rows, err := scopedAssetMembers(t.Context(), source, "a", tc.event, "s", tc.request, tc.pending, stored)
			if (err != nil) != tc.fail || len(rows) != tc.size || len(db.Commands) != len(tc.steps) {
				t.Fatal(rows, err)
			}
			if tc.name == "different" && rows[5]["role"] != "Manager" {
				t.Fatal(rows)
			}
			if tc.name == "all" {
				if rows[0]["organizerOnly"] != true || rows[1]["managerGrantedByUserId"] != "u" || rows[2]["requestKind"] != "invite" || rows[3]["requestKind"] != "join" {
					t.Fatal(rows)
				}
				for _, m := range rows[4:] {
					if m["role"] != "Member" {
						t.Fatal(m)
					}
				}
				if db.Commands[0].Lookup("pipeline", "1", "$project", "requests", "$filter", "cond", "$and", "0", "$in", "1", "1").StringValue() != "e" {
					t.Fatal(db.Commands[0])
				}
			}
		})
	}
}

func TestMemberDirectory(t *testing.T) {
	ctx := t.Context()
	rows := eventRows(bson.M{"userId": "u", "name": "first"}, bson.M{"userId": "u", "name": "second"})
	db := testdb.Offline(t, rows, rows, testdb.Failure())
	if r, e := MembersByOwners(ctx, nil, "asset", nil); r != nil || e != nil {
		t.Fatal(r, e)
	}
	if r, e := MembersByOwners(ctx, db.DB, "asset", []string{"a"}); len(r) != 2 || e != nil {
		t.Fatal(r, e)
	}
	if r, e := memberProfiles(ctx, nil, nil, nil); len(r) != 0 || e != nil {
		t.Fatal(r, e)
	}
	if r, e := memberProfiles(ctx, db.DB, []string{"u", "u"}, bson.M{"name": 1}); len(r) != 1 || r["u"]["name"] != "first" || e != nil {
		t.Fatal(r, e)
	}
	if _, e := memberProfiles(ctx, db.DB, []string{"u"}, nil); e == nil {
		t.Fatal("lookup")
	}
}

func TestVIPOffer(t *testing.T) {
	offer := func(pricing any) bson.D {
		return eventRows(bson.M{"status": "pending", "requestKind": "invite", "eventVipOfferedPricing": pricing})
	}
	valid := bson.M{"enabled": true, "audience": bson.M{"enabled": true, "vipPrice": 5}}
	for _, tc := range []struct {
		result            bson.D
		failed, available bool
	}{
		{testdb.Failure(), true, false}, {eventRows(), false, false}, {eventRows(bson.M{"status": "accepted"}), false, false}, {eventRows(bson.M{"status": "pending"}), false, false},
		{offer("invalid"), true, false}, {offer(nil), false, false}, {offer(bson.M{"enabled": false}), false, false}, {offer(bson.M{}), false, false},
		{offer(bson.M{"audience": bson.M{}}), false, false}, {offer(bson.M{"audience": bson.M{"enabled": false}}), false, false}, {offer(bson.M{"audience": bson.M{"enabled": true}}), false, false},
		{offer(valid), false, true}, {eventRows(bson.M{"eventVipAcceptedAtIso": "now", "eventVipOfferedPricing": valid}), false, true},
	} {
		cfg, err := VIPPricingOffer(t.Context(), testdb.Offline(t, tc.result).DB, "e", "u")
		if (err != nil) != tc.failed || (cfg != nil) != tc.available || cfg != nil && *cfg.Audience.VipPrice != 5 {
			t.Fatal(tc, cfg, err)
		}
	}
}
