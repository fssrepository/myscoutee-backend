package controller

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	account "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestGameSettingsWrite(t *testing.T) {
	const choices = `{"userId":"me","gameSettings":{"enabled":true,"newContacts":false,"met":true,"excludeAfterSecondMeeting":true}}`
	for _, tc := range []struct {
		name, body      string
		matched, status int
	}{
		{"partial", `{"userId":"me","gameSettings":{"enabled":true}}`, 0, 400},
		{"wrong profile", strings.Replace(choices, "me\"", "someone-else\"", 1), 0, 400},
		{"mixed", strings.Replace(choices, "{", `{"filterPreferences":{},`, 1), 0, 400},
		{"inconsistent participation", strings.Replace(choices, `"enabled":true`, `"enabled":false`, 1), 0, 400},
		{"non-public", choices, 0, 403},
		{"room choices only", choices, 1, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, testdb.Written(tc.matched))
			var a account.Accounts
			a.DB = db.DB
			w := httptest.NewRecorder()
			r := httptest.NewRequest("POST", "/auth/me/filter-preferences", strings.NewReader(tc.body))
			saveFilters(w, r, a, &account.Principal{User: bson.M{"userId": "me"}})
			if w.Code != tc.status {
				t.Fatal(w.Code)
			}
			if tc.status == 400 {
				if len(db.Commands) != 0 {
					t.Fatal(db.Commands)
				}
				return
			}
			if len(db.Commands) != 1 {
				t.Fatal(db.Commands)
			}
			write := db.Commands[0].Lookup("updates", "0").Document()
			filter := write.Lookup("q").Document()
			settings := write.Lookup("u", "$set", "gameSettings").Document()
			if filter.Lookup("userId").StringValue() != "me" || filter.Lookup("profileStatus").StringValue() != "public" || !settings.Lookup("enabled").Boolean() || settings.Lookup("newContacts").Boolean() || !settings.Lookup("met").Boolean() || !settings.Lookup("excludeAfterSecondMeeting").Boolean() {
				t.Fatal(write)
			}
		})
	}
}
