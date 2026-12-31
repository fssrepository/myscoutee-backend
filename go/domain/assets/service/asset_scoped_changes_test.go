package service

import (
	events "github.com/fssrepository/myscoutee-backend/go/domain/events/service"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"testing"
)

func TestManagedAsset(t *testing.T) {
	for i := range 4 {
		params := [4]string{"a", "e", "s", "u"}
		params[i] = ""
		if _, code := managedAsset(t.Context(), nil, params[0], params[1], params[2], params[3]); code != 403 {
			t.Fatal(i)
		}
	}
	asset, none, fail := assetRows(assetWithRequests()), assetRows(), testdb.Failure()
	scoped := assetRows(bson.M{"assetSettingsByType": bson.M{"Supplies": bson.M{"a": bson.M{"addedByUserId": "u"}}}})
	for _, tc := range []struct {
		steps []bson.D
		want  int
	}{
		{[]bson.D{none}, 403}, {[]bson.D{fail}, 503}, {[]bson.D{asset, assetRows(bson.M{})}, 200}, {[]bson.D{asset, fail}, 503},
		{[]bson.D{asset, none, fail}, 503}, {[]bson.D{asset, none, none}, 403}, {[]bson.D{asset, none, scoped}, 200},
	} {
		got, code := managedAsset(t.Context(), testdb.Offline(t, tc.steps...).DB, "a", "e", "s", "u")
		if code != tc.want || (got != nil) != (code == 200) {
			t.Fatal(tc, got, code)
		}
	}
}

func TestScopedBookingIsolation(t *testing.T) {
	req := func(id, uid, status string) bson.M { r := borrowRequest(uid, status); r["id"] = id; return r }
	prior := req("1", "u", "pending")
	prior["booking"].(bson.M)["paymentSessionId"] = "private"
	manual := req("m", "m", "accepted")
	manual["requestKind"] = "manual"
	other := req("z", "z", "pending")
	other["booking"].(bson.M)["subEventId"] = "elsewhere"
	current := assetWithRequests(prior, manual, req("own", "owner", "accepted"), other, bson.M{}, req("2", "v", "accepted"), req("3", "gone", "pending"), req("4", "drop", "pending"), req("del", "u", "D"), req("lonely", "unknown", "D"))
	members := []bson.M{{}, {"userId": "owner"}, {"id": "2", "userId": "v"}, {"userId": "u", "statusText": "note"}, {"userId": "new", "name": "New"}, {"userId": "gone", "status": "removed"}, {"userId": "old", "status": "deleted"}}
	rows, code := replaceScopedRequests(current, "e", "s", members, map[string]bson.M{"v": {"name": "V"}}, "now")
	if code != 200 || len(rows) != 11 {
		t.Fatal(rows, code)
	}
	if rows[0]["note"] != "note" || rows[0]["booking"].(bson.M)["paymentSessionId"] != "private" || rows[5]["name"] != "V" || !deletedRequest(rows[6]) || !deletedRequest(rows[7]) || deletedRequest(assetRequests(current)[7]) {
		t.Fatal(rows)
	}
	for _, r := range rows[1:4] {
		if deletedRequest(r) {
			t.Fatal(r)
		}
	}
	booking := rows[10]["booking"].(bson.M)
	if booking["paymentSessionId"] != nil || booking["startAtIso"] == nil || rows[10]["name"] != "New" {
		t.Fatal(rows[10])
	}
	rows, code = replaceScopedRequests(assetWithRequests(prior), "e", "s", []bson.M{{"userId": "u"}, {"userId": "u"}}, nil, "now")
	if code != 200 || !deletedRequest(rows[0]) {
		t.Fatal(rows, code)
	}
	if _, code := replaceScopedRequests(current, "e", "s", []bson.M{{"id": "1", "userId": "v"}}, nil, "now"); code != 409 {
		t.Fatal(code)
	}
}

func TestReplaceScopedAssetMembers(t *testing.T) {
	asset, none, fail := assetRows(assetWithRequests()), assetRows(), testdb.Failure()
	m := bson.M{"id": "r", "userId": "u"}
	for _, tc := range []struct {
		steps   []bson.D
		members []bson.M
		want    int
	}{
		{[]bson.D{none}, nil, 403}, {[]bson.D{asset, fail}, nil, 503}, {[]bson.D{asset, none}, []bson.M{m, m}, 409},
		{[]bson.D{asset, assetRows(bson.M{"userId": "owner"}), fail}, nil, 503}, {[]bson.D{asset, none, fail}, nil, 503}, {[]bson.D{asset, none}, []bson.M{m}, 200},
	} {
		got, code := ReplaceScopedAssetMembers(t.Context(), assetDB(t, tc.steps...).DB, "a", "e", "s", "owner", tc.members)
		if code != tc.want || code == 200 && (len(assetRequests(got.Before)) != 0 || len(assetRequests(got.After)) != 1) {
			t.Fatal(got, code, tc)
		}
	}
}

func TestApplyScopedMember(t *testing.T) {
	m := &events.ManagedMemberAction{Target: "u", ID: "a", Event: "e", Stage: "s", Actor: "owner", Current: bson.M{"syncKey": "r"}}
	wrong := borrowRequest("u", "pending")
	wrong["id"] = "other"
	m.Asset = assetWithRequests(wrong, borrowRequest("v", "pending"), borrowRequest("u", "D"), bson.M{"userId": "u"})
	if _, code := ApplyScopedMember(t.Context(), nil, m, nil); code != 409 {
		t.Fatal(code)
	}
	row := borrowRequest("u", "pending")
	m.Asset = assetWithRequests(wrong, row)
	if _, code := ApplyScopedMember(t.Context(), testdb.Offline(t, testdb.Failure()).DB, m, nil); code != 503 {
		t.Fatal(code)
	}
	for _, status := range []string{"accepted", "removed"} {
		got, code := ApplyScopedMember(t.Context(), assetDB(t).DB, m, bson.M{"userId": "u", "status": status})
		if code != 200 || requestsByID(assetRequests(got.After))["other"]["status"] != "pending" || deletedRequest(requestsByID(assetRequests(got.After))["r"]) != (status == "removed") {
			t.Fatal(got, code)
		}
	}
	for _, owner := range []string{"u", "owner"} {
		m.Asset["ownerUserId"] = owner
		if owner != m.Target {
			row["requestKind"] = "manual"
		}
		if got, code := ApplyScopedMember(t.Context(), nil, m, nil); got != nil || code != 200 {
			t.Fatal(got, code)
		}
	}
}
