package service

import (
	"slices"
	"testing"

	groups "github.com/fssrepository/myscoutee-backend/go/domain/groups/api"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	accounts "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
	"github.com/fssrepository/myscoutee-base/server/go/domain/platform/config"
	platform "github.com/fssrepository/myscoutee-base/server/go/domain/platform/service"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestResolveDemoAdmin(t *testing.T) {
	if initials("@site") != "AD" || initials("árvíz tűrő.last@example.org") != "ÁT" || initials("noel@site") != "N" {
		t.Fatal("initials")
	}
	fail := testdb.Failure()
	const ava = "admin-demo-ava"
	const noel = "admin-demo-noel"
	users := func(rows ...bson.M) bson.D { return testdb.Rows("users", rows...) }
	for _, tc := range []struct {
		requested string
		steps     []bson.D
		want      int
		name      string
	}{
		{"", []bson.D{users()}, 200, "Ava Moderation"},
		{noel, []bson.D{users()}, 200, "Noel Safety"},
		{ava, []bson.D{fail}, 503, ""},
		{"", []bson.D{fail}, 503, ""},
		{"profile", []bson.D{users(), users()}, 403, ""},
		{"profile", []bson.D{users(bson.M{"accountUserId": ava}), users()}, 403, ""},
		{"profile", []bson.D{users(bson.M{"accountUserId": noel, "workspaceGroupId": groups.BaseIDs[0]}), users()}, 403, ""},
		{" profile ", []bson.D{users(bson.M{"accountUserId": noel, "workspaceGroupId": groups.BaseIDs[0], "hostTier": "ADMIN", "name": " Workspace "}), users(bson.M{"name": "Account", "images": bson.A{"image"}})}, 200, "Workspace"},
	} {
		db := testdb.Offline(t, tc.steps...)
		a := accounts.Accounts{Config: &config.Runtime{}}
		a.DB, a.Demo = db.DB, true
		got, code := ResolveAdmin(t.Context(), a, nil, tc.requested)
		if code != tc.want || got.User.Name != tc.name || len(db.Commands) != len(tc.steps) {
			t.Fatal(tc, got, code)
		}
		if tc.name == "Workspace" && (got.Group == nil || *got.Group != groups.BaseIDs[0] || got.User.ID != "profile" || !slices.Equal(got.User.Images, []string{"image"})) {
			t.Fatal(got)
		}
	}
	if _, code := ResolveAdmin(t.Context(), accounts.Accounts{Config: &config.Runtime{}}, nil, ""); code != 403 {
		t.Fatal(code)
	}
}

func TestResolveFirebaseAdmin(t *testing.T) {
	const email = "admin@example.org"
	for _, tc := range []struct {
		admin            bool
		email, requested string
		steps            []bson.D
		want             int
	}{
		{false, email, "", nil, 403}, {true, "other@example.org", "", nil, 403},
		{true, email, "profile", []bson.D{testdb.Failure()}, 503},
		{true, email, email, []bson.D{testdb.Rows("users")}, 200},
		{true, email, "workspace", []bson.D{testdb.Rows("users", bson.M{"accountUserId": email, "workspaceGroupId": groups.BaseIDs[1], "hostTier": "Admin"}), testdb.Rows("users")}, 200},
	} {
		db := testdb.Offline(t, append([]bson.D{testdb.Rows("appSettings", bson.M{"adminAccessEnabled": true, "adminEmails": bson.A{email}})}, tc.steps...)...)
		a := accounts.Accounts{Config: &config.Runtime{StartupFirebase: true}, Settings: platform.NewSettings(t.Context(), db.DB, nil)}
		a.DB = db.DB
		p := &accounts.Principal{Admin: tc.admin}
		p.Email = tc.email
		got, status := ResolveAdmin(t.Context(), a, p, tc.requested)
		if status != tc.want || status == 200 && (got.User.Email != email || got.User.ID != tc.requested) || len(db.Commands) != 1+len(tc.steps) {
			t.Fatal(tc, got, status)
		}
	}
}

func TestOtherAdmins(t *testing.T) {
	if got, err := OtherAdmins(t.Context(), nil, true, nil, "admin-demo-ava"); err != nil || !slices.Equal(got, []string{"admin-demo-noel"}) {
		t.Fatal(got, err)
	}
	if got, err := OtherAdmins(t.Context(), nil, false, nil, "owner"); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
	configured := []string{"me", "A@example.org", "a", "b", "unknown"}
	if _, err := OtherAdmins(t.Context(), testdb.Offline(t, testdb.Failure()).DB, false, configured, "me"); err == nil {
		t.Fatal("lookup")
	}
	db := testdb.Offline(t, testdb.Rows("users", bson.M{"userId": "a", "email": "a@example.org"}, bson.M{"userId": "other", "email": "A@example.org"}, bson.M{"userId": "b", "profileStatus": " BLOCKED "}))
	got, err := OtherAdmins(t.Context(), db.DB, false, configured, "me")
	if err != nil || !slices.Equal(got, []string{"a", "unknown"}) || db.Commands[0].Lookup("filter", "$or", "1", "email", "$in", "1").StringValue() != "a@example.org" {
		t.Fatal(got, err)
	}
}
