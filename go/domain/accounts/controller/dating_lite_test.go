package controller

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/domain/accounts/dto"
	"github.com/fssrepository/myscoutee-backend/go/domain/accounts/service"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"github.com/fssrepository/myscoutee-base/server/go/common/bootstrap"
	auth "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/controller"
	account "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestLiteDiscoveryPages(t *testing.T) {
	viewer := bson.M{"userId": "actor", "name": "Member", "profileStatus": "public", "workspaceGroupId": "group"}
	peer := func(id string, age int) bson.M {
		return bson.M{"userId": id, "name": id, "age": age, "profileStatus": "public"}
	}
	replies := []bson.D{
		testdb.Rows("users", viewer, peer("first", 25), peer("second", 28), peer("older", 29), peer("friend", 26), peer("rated", 27)),
		testdb.Rows("userFriendships", bson.M{"leftUserId": "actor", "rightUserId": "friend"}),
		testdb.Rows("userRates", bson.M{"mode": "pair", "relatedUserId": "rated", "secondaryRelatedUserId": "other"}),
		testdb.Rows("userAffinityEdges", bson.M{"leftUserId": "first", "rightUserId": "actor", "affinityScore": 0.8}),
		testdb.Rows("userRates", bson.M{"ownerUserId": "actor", "relatedUserId": "second", "createdDate": "2026-07-12T00:00:00Z"}),
		testdb.Rows("events"),
		testdb.Rows("activityMembers", bson.M{"userId": "second", "actionAtIso": "2026-07-13T00:00:00Z"}),
		testdb.Rows("userFilterPreferences", bson.M{"userId": "actor", "ageMin": 25, "ageMax": 28}),
	}
	request := func(t *testing.T, body string, status int, responses ...bson.D) dto.UserGameCardsQueryResponse {
		t.Helper()
		db := testdb.Offline(t, responses...)
		var a account.Accounts
		a.DB = db.DB
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/game-cards/query", strings.NewReader(body))
		queryCards(w, r, a, &account.Principal{User: viewer})
		var page dto.UserGameCardsQueryResponse
		if w.Code != status || len(db.Commands) != len(responses) {
			t.Fatalf("status %d, commands %v", w.Code, db.Commands)
		}
		if status == 200 {
			if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
				t.Fatal(err)
			}
			if db.Commands[0].Lookup("filter", "workspaceGroupId").StringValue() != "group" || db.Commands[len(db.Commands)-1].Lookup("filter", "userId").StringValue() != "actor" {
				t.Fatal("incorrect workspace or filter owner")
			}
		} else if w.Body.Len() != 0 {
			t.Fatal("partial cards returned on error")
		}
		return page
	}
	first := request(t, `{"mode":"single","pageSize":1}`, 200, replies...)
	if first.FilterCount != 2 || !slices.Equal(first.CardUserIDs, []string{"first"}) || first.NextCursor == nil || *first.NextCursor != "1" || len(first.Users) != 1 {
		t.Fatalf("first page %+v", first)
	}
	for _, body := range []string{`{"pageSize":1,"cursor":"1"}`, `{"pageSize":1,"cursor":"1","excludedCardUserIds":["first"]}`} {
		next := request(t, body, 200, replies...)
		if next.FilterCount != 2 || !slices.Equal(next.CardUserIDs, []string{"second"}) || next.NextCursor != nil || len(next.Users) != 1 {
			t.Fatalf("next page %+v", next)
		}
	}
	request(t, "{", 400)
	for i := range replies {
		responses := append(slices.Clone(replies[:i]), testdb.Failure())
		request(t, "{}", 503, responses...)
	}
}

func TestLiteSocialCardsAfterRating(t *testing.T) {
	peer := func(id string) bson.M { return bson.M{"userId": id, "name": id, "profileStatus": "public"} }
	viewer := peer("me")
	viewer["homeGameRateProjectionVersion"] = 1
	viewer["homeGameRatedUserIds"] = bson.A{}
	viewer["homeGameRatedPairKeys"] = bson.A{"a:b"}
	for _, tc := range []struct {
		body, want string
		more       bool
	}{
		{`{"mode":"outside-network","pageSize":1}`, "outside-network:me:a:c", true},
		{`{"mode":"outside-network","pageSize":1,"cursor":"1","excludedSocialCardIds":["outside-network:me:a:c"]}`, "outside-network:me:b:c", false},
	} {
		db := testdb.Offline(t, testdb.Rows("users", viewer, peer("a"), peer("b"), peer("c")), testdb.Rows("userFriendships"))
		var a account.Accounts
		a.DB = db.DB
		w := httptest.NewRecorder()
		queryCards(w, httptest.NewRequest("POST", "/game-cards/query", strings.NewReader(tc.body)), a, &account.Principal{User: viewer})
		var page dto.UserGameCardsQueryResponse
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &page) != nil || page.FilterCount != 2 || len(page.SocialCards) != 1 || page.SocialCards[0].ID != tc.want || (page.NextCursor != nil) != tc.more || len(page.Users) != 2 || len(db.Commands) != 2 {
			t.Fatal(w.Code, w.Body, len(db.Commands))
		}
	}
}

func invalidProfileBirthdays() []string {
	return []string{
		`"age":50`, `"birthday":null`, `"birthday":20000101`, `"birthday":""`,
		`"birthday":"2001-02-29"`, `"birthday":"2000-01-01T00:00:00Z"`,
		`"birthday":"2999-01-01"`, `"birthday":"2020-01-01","age":99,"admin":true,"operator":true`,
	}
}

func TestLiteProfileWriteValidation(t *testing.T) {
	t.Setenv("FIREBASE_ENABLED", "false")
	t.Setenv("AUTH_MAX_ACTIVE_SESSIONS", "-1")
	for _, path := range []string{"/auth/me/profile", "/auth/me/profile-ext"} {
		t.Run(path, func(t *testing.T) {
			db := testdb.Offline(t, testdb.Rows("deploymentConfigurations"), testdb.Rows("affinityConfigs"), testdb.Rows("userExperienceProfiles"), testdb.DuplicateKey())
			a, err := auth.NewAuth(t.Context(), bootstrap.Databases{Demo: db.DB, Real: db.DB}, nil)
			if err != nil {
				t.Fatal(err)
			}
			mux := http.NewServeMux()
			a.RegisterProfileWrites(mux, service.ProfileWriter{})
			actor := &account.Principal{User: bson.M{"userId": "actor", "profileStatus": "public", "interfaceMode": "advanced", "gameSettings": bson.M{"enabled": false}}}
			actor.UserID = "actor"
			save := func(fields string, status int) {
				t.Helper()
				body := `{"id":"actor","name":"Edited",` + fields + `}`
				if path == "/auth/me/profile-ext" {
					body = `{"birthday":"1990-01-01","profile":` + body + `,"experienceEntries":[]}`
				}
				r := httptest.NewRequest("POST", path, strings.NewReader(body))
				r.Header.Set("X-App-Session-Kind", "demo")
				w := httptest.NewRecorder()
				mux.ServeHTTP(w, account.WithDelegatedActor(r, actor))
				if w.Code != status {
					t.Fatalf("fields %s: %d want %d", fields, w.Code, status)
				}
			}
			for _, fields := range invalidProfileBirthdays() {
				save(fields, 400)
			}
			save(`"profileStatus":"host only","birthday":"1990-01-01"`, 400)
			save(`"previousProfileStatus":"host only","birthday":"1990-01-01"`, 400)
			if len(db.Commands) != 1 {
				t.Fatal("invalid input reached storage", db.Commands)
			}
			save(`"birthday":"1990-01-01","age":7,"profileStatus":"friends only","operator":true,"interfaceMode":"lite"`, 409)
			if len(db.Commands) != 4 {
				t.Fatal(db.Commands)
			}
			command := db.Commands[3]
			set := command.Lookup("update", "$set").Document()
			if command.Lookup("query", "userId").StringValue() != "actor" || set.Lookup("age").AsInt64() != int64(time.Now().Year()-1990) ||
				set.Lookup("birthday").StringValue() != "1990-01-01" || set.Lookup("profileStatus").StringValue() != "friends only" ||
				set.Lookup("operator").Boolean() || set.Lookup("gameSettings").Type != 0 || set.Lookup("interfaceMode").Type != 0 {
				t.Fatal(command)
			}
		})
	}
}

// Sign-in, profile writes and logout are exercised by flows/profile-state/lite-discovery.
// The controller receives the authenticated profile and a workspace-scoped result.
func TestLiteSignInProfileAndDiscovery(t *testing.T) {
	users := []bson.M{
		bson.M{"userId": "actor", "name": "Member", "age": 32, "profileStatus": "public", "status": "A"},
		bson.M{"userId": "first", "name": "First", "age": 25, "profileStatus": "public", "status": "A"},
		bson.M{"userId": "second", "name": "Second", "age": 28, "profileStatus": "public", "status": "A"},
		bson.M{"userId": "older", "name": "Older", "age": 40, "profileStatus": "public", "status": "A"},
		bson.M{"userId": "host", "name": "Host", "gameSettings": bson.M{"enabled": false}, "profileStatus": "public", "status": "A", "age": 26},
		bson.M{"userId": "private", "name": "Private", "age": 26, "profileStatus": "friends only", "status": "F"},
		bson.M{"userId": "operator", "name": "Operator", "age": 26, "profileStatus": "public", "status": "A", "operator": true},
	}
	viewer := users[0]
	cards := func(body string) dto.UserGameCardsQueryResponse {
		t.Helper()
		db := testdb.Offline(t, testdb.Rows("users", users...), testdb.Rows("userFriendships"), testdb.Rows("userRates"), testdb.Rows("userAffinityEdges"), testdb.Rows("userRates"), testdb.Rows("events"), testdb.Rows("activityMembers"), testdb.Rows("userFilterPreferences", bson.M{"userId": "actor", "ageMin": 25, "ageMax": 28}))
		var a account.Accounts
		a.DB = db.DB
		w := httptest.NewRecorder()
		queryCards(w, httptest.NewRequest("POST", "/game-cards/query", strings.NewReader(body)), a, &account.Principal{User: viewer})
		var result dto.UserGameCardsQueryResponse
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil {
			t.Fatalf("cards: %d %s", w.Code, w.Body.String())
		}
		if len(db.Commands) > 0 && db.Commands[0].Lookup("filter", "workspaceGroupId").Type != bson.TypeNull {
			t.Fatal("missing global workspace restriction")
		}
		return result
	}
	page := cards(`{"mode":"single","pageSize":1}`)
	if page.FilterCount != 2 || len(page.CardUserIDs) != 1 || page.NextCursor == nil {
		t.Fatalf("first page: count=%d ids=%v", page.FilterCount, page.CardUserIDs)
	}
	next := cards(fmt.Sprintf(`{"pageSize":1,"cursor":%q,"excludedCardUserIds":[%q]}`, *page.NextCursor, page.CardUserIDs[0]))
	ids := slices.Concat(page.CardUserIDs, next.CardUserIDs)
	slices.Sort(ids)
	if !slices.Equal(ids, []string{"first", "second"}) || next.NextCursor != nil {
		t.Fatalf("unexpected pages: %v", ids)
	}
	for _, settings := range []struct{ enabled, newContacts bool }{
		{false, false}, {true, false}, {true, true},
	} {
		viewer["gameSettings"] = bson.M{"enabled": settings.enabled, "newContacts": settings.newContacts, "met": settings.enabled, "excludeAfterSecondMeeting": true}
		for _, visibility := range []string{"friends only", "inactive", "public"} {
			viewer["profileStatus"] = visibility
			want := 0
			if visibility == "public" && settings.enabled && settings.newContacts {
				want = 2
			}
			if got := cards(`{}`); got.FilterCount != want || len(got.CardUserIDs) != want {
				t.Fatalf("%s settings=%+v count=%d ids=%v", visibility, settings, got.FilterCount, got.CardUserIDs)
			}
		}
	}
}
