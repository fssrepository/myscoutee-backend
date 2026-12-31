package service

import (
	"maps"
	"slices"
	"strings"
	"testing"

	groups "github.com/fssrepository/myscoutee-backend/go/domain/groups/api"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func communityRows(rows ...bson.M) bson.D { return testdb.Rows("communityGroups", rows...) }
func communityDB(t *testing.T, steps ...bson.D) *testdb.Mock {
	t.Helper()
	db := testdb.Offline(t)
	db.Respond = func(cmd string, body bson.M) bson.D {
		if i := len(db.Commands) - 1; i < len(steps) {
			return steps[i]
		}
		switch cmd {
		case "find", "aggregate":
			return testdb.Rows(body[cmd].(string))
		case "insert", "update", "delete":
			return testdb.Written(1)
		case "distinct":
			return bson.D{{Key: "ok", Value: 1}, {Key: "values", Value: bson.A{}}}
		}
		t.Fatalf("unexpected command %s", cmd)
		return nil
	}
	return db
}

func TestCommunityActorAndMemberships(t *testing.T) {
	ctx := t.Context()
	none, fail := communityRows(), testdb.Failure()
	if actor, status := Actor(ctx, nil, nil); actor != "" || status != 401 {
		t.Fatal(actor, status)
	}
	if actor, status := Actor(ctx, testdb.Offline(t, none).DB, bson.M{"userId": "u"}); actor != "u" || status != 404 {
		t.Fatal(actor, status)
	}
	if actor, status := Actor(ctx, testdb.Offline(t, fail).DB, bson.M{"userId": "u", "accountUserId": "parent"}); actor != "parent" || status != 503 {
		t.Fatal(actor, status)
	}
	for _, tc := range []struct {
		id          string
		reply       bson.D
		admin, fail bool
	}{{"", nil, false, false}, {"g", none, false, false}, {"g", fail, false, true}, {"g", communityRows(bson.M{}), true, false}} {
		if admin, err := isAdmin(ctx, testdb.Offline(t, tc.reply).DB, tc.id, "u"); admin != tc.admin || (err != nil) != tc.fail {
			t.Fatal(tc, admin, err)
		}
	}
	for _, tc := range []struct {
		reply bson.D
		fail  bool
	}{{none, false}, {fail, true}} {
		if out, err := memberGroups(ctx, testdb.Offline(t, tc.reply).DB, "u", true); (err != nil) != tc.fail || len(out.managed) != 0 {
			t.Fatal(out, err)
		}
	}
	oid := bson.NewObjectID()
	db := testdb.Offline(t, communityRows(bson.M{"ownerId": oid.Hex(), "role": "Admin"}), communityRows(bson.M{"_id": oid}))
	out, err := memberGroups(ctx, db.DB, "u", true)
	if err != nil || !slices.Equal(out.managed, []string{oid.Hex()}) || len(out.joined) != 0 || db.Commands[0].Lookup("filter", "role").StringValue() != "Admin" {
		t.Fatal(out, err)
	}
}

func TestCommunityAudience(t *testing.T) {
	a := audience{accepted: []bson.M{{"userId": "u"}, {"userId": "v"}, {"userId": "u"}}}
	if a.member("x") || !a.member("v") {
		t.Fatal("wrong audience")
	}
	for _, tc := range []struct {
		all  bool
		ids  []string
		want bson.A
		ok   bool
	}{
		{true, nil, bson.A{"u", "v"}, true}, {false, nil, nil, false}, {false, make([]string, 10001), nil, false},
		{false, []string{"x"}, nil, false}, {false, []string{"v", "u", "v"}, bson.A{"v", "u"}, true},
	} {
		if got, ok := a.selectAudience(tc.all, tc.ids); ok != tc.ok || !slices.Equal(got, tc.want) {
			t.Fatal(got, ok)
		}
	}
}

func TestCommunityProviderCatalog(t *testing.T) {
	for _, raw := range []string{"", "https://host/path a", "https://host/%", "http://host", "https:///path", "https://user@host", "https://bad_host", "https://árvíz.test", "https://host/" + strings.Repeat("x", 2048), "https://host/\n"} {
		if providerURL(raw) {
			t.Fatal(raw)
		}
	}
	for _, raw := range []string{"https://[::1]/", "https://AZ9.example-test"} {
		if !providerURL(raw) {
			t.Fatal(raw)
		}
	}
	row := bson.M{"id": " EXAMPLE ", "name": "Name", "purpose": "Purpose", "url": "https://site.test", "configured": true, "secret": "omit"}
	for _, key := range []string{"id", "name", "purpose", "url"} {
		bad := maps.Clone(row)
		delete(bad, key)
		if got, status := AvailableProviders(t.Context(), testdb.Offline(t, communityRows(bad)).DB); got != nil || status != 500 {
			t.Fatal(key, status, got)
		}
	}
	if _, status := AvailableProviders(t.Context(), testdb.Offline(t, testdb.Failure()).DB); status != 503 {
		t.Fatal(status)
	}
	got, status := AvailableProviders(t.Context(), testdb.Offline(t, communityRows(row)).DB)
	if status != 200 || len(got) != 1 || got[0]["id"] != "example" || got[0]["secret"] != nil || got[0]["configured"] != true {
		t.Fatal(status, got)
	}
}

func TestCaseParticipantVisibility(t *testing.T) {
	row := bson.M{"baseGroupId": groups.BaseIDs[1], "ownerAccountId": "owner", "participantAccountIds": bson.A{"owner", "regular", "support", "audience", "pending"}, "audienceAccountIds": bson.A{"audience"},
		"support":      bson.A{bson.M{"accountId": "owner", "status": "accepted"}, bson.M{"accountId": "support", "status": "pending"}, bson.M{"accountId": "audience", "status": "accepted"}},
		"memberStates": bson.M{"support": "accepted", "pending": "pending"},
		"offers":       bson.A{bson.M{"id": "other", "providerAccountId": "other"}, bson.M{"_id": "own", "providerAccountId": "support"}}}
	c, err := Conversation(t.Context(), testdb.Offline(t, communityRows(row)).DB, "case")
	if err != nil || c == nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		user, offer string
		want        bool
	}{
		{"", "", false}, {"absent", "", false}, {"pending", "", false}, {"owner", "", true}, {"audience", "", true}, {"regular", "other", true},
		{"support", "", false}, {"support", "own", true}, {"support", "other", false}, {"regular", "missing", false},
	} {
		if c.Includes(tc.user, tc.offer) != tc.want {
			t.Error(tc)
		}
	}
	c.Chat = []string{"support"}
	if !c.Includes("support", "") {
		t.Fatal("missing chat access")
	}
	c.Base = "other"
	if c.Includes("regular", "") {
		t.Fatal("wrong workspace")
	}
	for _, tc := range []struct {
		reply bson.D
		want  bool
	}{{communityRows(), false}, {communityRows(row), true}} {
		if ok, err := Participant(t.Context(), testdb.Offline(t, tc.reply).DB, "case", "regular", ""); err != nil || ok != tc.want {
			t.Fatal(ok, err)
		}
	}
}
