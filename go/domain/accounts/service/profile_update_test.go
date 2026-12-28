package service

import (
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/domain/accounts/repository"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	base "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestRegistrationStartsInLiteAndPreservesSavedMode(t *testing.T) {
	for _, u := range []bson.M{
		{"profileStatus": "onboarding"},
		{"profileStatus": "public", "interfaceMode": "advanced"},
	} {
		db := testdb.Offline(t, testdb.Rows("affinityConfigs"), testdb.Rows("userExperienceProfiles"))
		fields := bson.M{}
		input := bson.M{"birthday": "1990-01-01", "interfaceMode": "advanced"}
		if code := (ProfileWriter{}).Enrich(t.Context(), base.Accounts{Sessions: base.Sessions{DB: db.DB}}, &base.Principal{User: u}, input, fields); code != 0 {
			t.Fatalf("profile update failed with %d", code)
		}
		if u["profileStatus"] == "onboarding" && fields["interfaceMode"] != "lite" {
			t.Fatal("expected a Lite registration")
		}
		if u["interfaceMode"] == "advanced" && fields["interfaceMode"] != nil {
			t.Fatal("editing the profile must not overwrite the saved mode")
		}
	}
}

func TestRegistrationFilterDefaults(t *testing.T) {
	for gender, want := range map[string]string{"man": "woman", "woman": "man"} {
		db := testdb.Offline(t, testdb.Written(1), testdb.Rows("userFilterPreferences", bson.M{"ageMin": 30, "genders": bson.A{gender}}))
		user := bson.M{"userId": "viewer", "gender": gender}
		if err := repository.InitializePreferences(t.Context(), db.DB, "viewer", defaultPreferences(user)); err != nil {
			t.Fatal(err)
		}
		op := db.Commands[0].Lookup("updates").Array().Index(0).Document()
		set := op.Lookup("u").Document()
		insert := set.Lookup("$setOnInsert").Document()
		if !op.Lookup("upsert").Boolean() || op.Lookup("q", "userId").StringValue() != "viewer" || set.Lookup("$set").Type != 0 ||
			insert.Lookup("genders").Array().Index(0).StringValue() != want || insert.Lookup("ageMin").AsInt64() != 18 || insert.Lookup("heightMaxCm").AsInt64() != 250 {
			t.Fatal(op)
		}
		saved, err := preferences(t.Context(), db.DB, user)
		if err != nil || saved == nil || *saved.AgeMin != 30 || len(saved.Genders) != 1 || saved.Genders[0] != gender {
			t.Fatal(saved, err)
		}
	}
}

func TestProfileAge(t *testing.T) {
	for _, tc := range []struct {
		birthday, today string
		age             int
		allowed         bool
	}{
		{"2008-07-14", "2026-07-13", 17, false},
		{"2008-07-14", "2026-07-14", 18, true},
		{"2008-07-14", "2026-07-15", 18, true},
		{"2008-02-29", "2026-02-28", 17, false},
		{"2008-02-29", "2026-03-01", 18, true},
		{"2007-02-29", "2026-03-01", 0, false},
		{"0000-01-01", "2026-03-01", 0, false},
		{"2000-1-02", "2026-03-01", 0, false},
		{"", "2026-03-01", 0, false},
	} {
		today, err := time.Parse(time.DateOnly, tc.today)
		if err != nil {
			t.Fatal(err)
		}
		if age, ok := profileAge(tc.birthday, today); age != tc.age || ok != tc.allowed {
			t.Errorf("birthday %q on %s: got (%d, %t), want (%d, %t)", tc.birthday, tc.today, age, ok, tc.age, tc.allowed)
		}
	}
}
