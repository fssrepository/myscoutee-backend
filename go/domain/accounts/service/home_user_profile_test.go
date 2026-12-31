package service

import (
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	base "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestHomeProfileDetails(t *testing.T) {
	raw := bson.A{bson.M{}, bson.M{"labelKey": "profile.gender", "privacy": "Private"}, bson.M{"labelKey": "key", "privacy": "Hosts"}, bson.M{"labelKey": "other", "privacy": "Friends"}}
	values := details(bson.M{"profileDetails": bson.A{bson.M{"title": "Test", "rows": raw}}})
	rows := list(doc(values[0])["rows"])
	if len(rows) != 3 || doc(rows[0])["privacy"] != "Public" || doc(rows[1])["privacy"] != "Private" || doc(rows[2])["privacy"] != "Friends" {
		t.Fatal(values)
	}
}

func TestProfileRead(t *testing.T) {
	const ext = "/auth/me/profile-ext?userId=u"
	empty, fail, w := accountRows(), testdb.Failure(), testdb.Written(1)
	user := bson.M{"userId": "u"}
	workspace := bson.M{"userId": "w", "accountUserId": "u"}
	parent := accountRows(user)
	read := func(path string, u bson.M, op bool, steps ...bson.D) (bson.M, error) {
		db := testdb.Offline(t, steps...)
		p := &base.Principal{User: u, Operator: op}
		if u["accountUserId"] != nil {
			p.Workspace = bson.M{"id": "g"}
		}
		out := bson.M{}
		err := Read(t.Context(), offlineAccounts(t, db), p, httptest.NewRequest("GET", path, nil), out)
		if len(steps) != len(db.Commands) {
			t.Fatalf("%v: %v %v", steps, db.Commands, err)
		}
		return out, err
	}
	if out, err := read("/auth/me", nil, true); err != nil || out["hostTier"] != "Operator" {
		t.Fatal(out, err)
	}
	if _, err := read(ext, nil, false); err == nil {
		t.Fatal("missing account")
	}
	if _, err := read("/auth/me", user, false, fail); err == nil {
		t.Fatal("expected activity error")
	}
	if out, err := read("/auth/me", user, false, accountResult(bson.M{"pendingCounterTracked": true}), empty, empty); err != nil || out["filterPreferences"] == nil {
		t.Fatal(out, err)
	}
	if _, err := read(ext, workspace, false, parent, empty, empty, accountRows(workspace)); err == nil {
		t.Fatal("nested profile")
	}
	for _, tc := range []struct {
		path  string
		user  bson.M
		steps []bson.D
	}{
		{ext, user, []bson.D{empty, empty, empty}}, {ext + "&groupId=", user, []bson.D{empty, empty, empty, w}},
		{ext + "&groupId=g", workspace, []bson.D{parent, empty, empty, parent, empty, empty, empty, w}},
	} {
		for i := range tc.steps {
			trial := append(slices.Clone(tc.steps[:i]), fail)
			if _, err := read(tc.path, tc.user, false, trial...); err == nil {
				t.Fatal(tc.path, i)
			}
		}
		out, err := read(tc.path, tc.user, false, tc.steps...)
		if err != nil || (doc(out["accountProfile"]) != nil) != (tc.user["accountUserId"] != nil) || doc(out["profileExt"])["profile"] == nil || out["filterPreferences"] == nil {
			t.Fatal(out, err)
		}
	}
}

func TestSharedMenuCounters(t *testing.T) {
	parent := accountRows(bson.M{"userId": "u", "activities": bson.M{"cars": 4}})
	child := accountRows(bson.M{"userId": "child", "accountUserId": "u", "feedCounters": bson.M{"counts": bson.M{"a": 2, "b": 1}}})
	for _, tc := range []struct {
		steps []bson.D
		feed  int
	}{{[]bson.D{parent}, 0}, {[]bson.D{child, parent}, 3}} {
		out, err := QueryMenuCounters(t.Context(), offlineAccounts(t, testdb.Offline(t, tc.steps...)), "u")
		if err != nil || out["cars"] != 4 || doc(out["menuCounters"])["feed"] != tc.feed {
			t.Fatal(out, err)
		}
	}
	for _, steps := range [][]bson.D{{testdb.Failure()}, {child, testdb.Failure()}} {
		if _, err := QueryMenuCounters(t.Context(), offlineAccounts(t, testdb.Offline(t, steps...)), "u"); err == nil {
			t.Fatal(steps)
		}
	}
}
