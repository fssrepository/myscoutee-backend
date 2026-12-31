package service

import (
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"testing"
)

func assetWithRequests(rows ...bson.M) bson.M {
	items := bson.A{}
	for _, r := range rows {
		items = append(items, r)
	}
	return bson.M{"assetId": "a", "ownerUserId": "owner", "requests": items}
}
func borrowRequest(uid, status string) bson.M {
	return bson.M{"id": "r", "userId": uid, "status": status, "requestKind": "borrow", "booking": bson.M{"eventId": "e", "subEventId": "s", "startAtIso": "2026-01-01T10:00:00Z", "endAtIso": "2026-01-02T10:00:00Z"}}
}

func TestAssetRequestAudits(t *testing.T) {
	prior := assetWithRequests(bson.M{"id": "a"}, bson.M{"id": "b"}, bson.M{"id": "c", "status": "D"})
	for _, full := range []bool{false, true} {
		patch := assetWithRequests(bson.M{"id": "d"}, bson.M{"id": "b", "status": "accepted"})
		preserveRequestAudits(prior, patch, full)
		rows := assetRequests(patch)
		byID := requestsByID(rows)
		if len(rows) != 4 || !deletedRequest(byID["a"]) || !deletedRequest(byID["c"]) || byID["b"]["status"] != "accepted" || deletedRequest(assetRequests(prior)[0]) || (requestID(rows[2]) == "d") != full {
			t.Fatal(rows)
		}
	}
	if len(requestsByID([]bson.M{{}})) != 0 || !sameRequest(nil, nil) || sameRequest(nil, bson.M{}) || sameRequest(bson.M{}, nil) || sameRequest(bson.M{"status": "D"}, bson.M{}) {
		t.Fatal("request comparison")
	}
	asset := bson.M{"policiesEnabled": true, "policies": bson.A{nil, bson.M{"required": false}, bson.M{"id": "required"}}}
	if acceptedPolicies(asset, nil) || !acceptedPolicies(asset, []string{"required"}) {
		t.Fatal("required policy")
	}
}

func TestBorrowPolicies(t *testing.T) {
	pending, accepted, deleted := borrowRequest("u", "pending"), borrowRequest("u", "accepted"), borrowRequest("u", "D")
	manual := bson.M{"requestKind": "manual"}
	fail, deny, allow := testdb.Failure(), assetRows(), accessRule("actorCanManageAsset")
	for _, tc := range []struct {
		name       string
		prev, next bson.M
		steps      []bson.D
		want, fail bool
	}{
		{"manual", nil, manual, nil, false, false}, {"transfer", pending, borrowRequest("other", "pending"), nil, false, false},
		{"deleted", deleted, nil, nil, false, false}, {"missing actor", borrowRequest("", "pending"), nil, nil, false, false},
		{"reject fails", pending, nil, []bson.D{fail}, false, true}, {"reject", pending, deleted, []bson.D{allow, deny}, true, false},
		{"cancel pending", pending, nil, []bson.D{deny, allow, deny}, true, false}, {"cancel approved", accepted, nil, []bson.D{deny}, false, false},
		{"missing user", nil, borrowRequest("", "pending"), nil, false, false}, {"restore", deleted, pending, nil, false, false}, {"new deleted", nil, deleted, nil, false, false},
		{"keep accepted", accepted, accepted, nil, false, false}, {"foreign", nil, borrowRequest("other", "pending"), nil, false, false},
		{"approve fails", pending, accepted, []bson.D{fail}, false, true}, {"denied", pending, accepted, []bson.D{deny}, false, false},
		{"approval", pending, accepted, []bson.D{allow, deny}, true, false}, {"create approved", nil, accepted, []bson.D{allow, deny, borrowingEvent()}, true, false},
		{"access fails", nil, pending, []bson.D{fail}, false, true}, {"no access", nil, pending, []bson.D{deny, deny, deny}, false, false},
		{"no window", nil, pending, append(borrowAccess(), deny), false, false}, {"window error", nil, pending, append(borrowAccess(), fail), false, true},
		{"within window", nil, pending, append(borrowAccess(), borrowingEvent()), true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			p := requestPolicies{db: db.DB, user: bson.M{"userId": "u"}, asset: assetWithRequests(), manage: true}
			got, err := p.allows(t.Context(), tc.prev, tc.next)
			if got != tc.want || (err != nil) != tc.fail || len(db.Commands) != len(tc.steps) {
				t.Fatal(got, err, db.Commands)
			}
		})
	}
	if ok, err := (requestPolicies{full: true}).allows(t.Context(), accepted, accepted); err != nil || !ok {
		t.Fatal(ok, err)
	}
	p := requestPolicies{asset: bson.M{"policiesEnabled": true, "policies": bson.A{bson.M{"id": "p"}}}}
	if ok, err := p.allows(t.Context(), nil, pending); ok || err != nil {
		t.Fatal(ok, err)
	}
}

func TestAssetRequestChanges(t *testing.T) {
	u := bson.M{"userId": "u"}
	old := assetWithRequests(bson.M{"id": "r", "requestKind": "manual"})
	next := assetWithRequests(bson.M{"id": "a", "requestKind": "manual"}, bson.M{"id": "b", "requestKind": "manual"})
	hidden := assetRows(bson.M{"userId": "owner", "blockedUserIds": bson.A{"u"}}, u)
	empty, fail := assetRows(), testdb.Failure()
	for _, tc := range []struct {
		before, patch bson.M
		full          bool
		steps         []bson.D
		want, fail    bool
	}{
		{nil, next, true, nil, true, false}, {old, old, false, nil, false, false}, {old, next, true, []bson.D{fail}, false, true},
		{old, next, false, []bson.D{empty, empty}, false, false}, {old, next, true, []bson.D{empty, empty}, true, false},
		{old, nil, true, []bson.D{empty, hidden}, true, false}, {old, assetWithRequests(bson.M{"id": "r", "requestKind": "manual", "status": "D"}), true, []bson.D{empty, hidden}, true, false},
		{assetWithRequests(), assetWithRequests(borrowRequest("u", "pending")), false, []bson.D{empty, empty, fail}, false, true},
	} {
		got, err := allowRequestChanges(t.Context(), testdb.Offline(t, tc.steps...).DB, u, tc.before, tc.patch, tc.full)
		if got != tc.want || (err != nil) != tc.fail {
			t.Fatal(tc, got, err)
		}
	}
}

func TestRequestPayments(t *testing.T) {
	req := borrowRequest("u", "accepted")
	req["booking"].(bson.M)["paymentSessionId"] = "session"
	active := assetWithRequests(req)
	active["pricing"] = bson.M{"cancellationPolicy": "policy"}
	gone := assetWithRequests(borrowRequest("u", "D"))
	next := assetWithRequests(borrowRequest("u", "pending"))
	for _, tc := range []struct {
		before, patch bson.M
		deferred      string
		want          int
	}{
		{nil, active, "", 503}, {active, nil, "", 503}, {active, nil, "r", 200}, {gone, next, "", 200}, {gone, gone, "", 200}, {next, next, "", 200}, {next, nil, "", 200},
	} {
		got, code := requestPayments(t.Context(), testdb.Offline(t, testdb.Failure()).DB, tc.before, tc.patch, tc.deferred)
		if code != tc.want || len(got) != 0 {
			t.Fatal(tc, code, got)
		}
	}
}
