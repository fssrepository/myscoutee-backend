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
		{"2008-07-14", "2026-06-15", 17, false},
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

func TestCompactProfile(t *testing.T) {
	writer := ProfileWriter{}
	if id, err := writer.JobGroup(t.Context(), nil, nil); err != nil || id != nil {
		t.Fatal(id, err)
	}
	for _, tc := range []struct {
		birthday any
		status   int
	}{{nil, 0}, {"", 0}, {"bad", 400}, {"1990-05-01", 0}} {
		db := testdb.Offline(t, accountRows(), accountRows())
		p := &base.Principal{Admin: true, User: bson.M{"profileStatus": "onboarding", "interfaceMode": "advanced", "gameSettings": bson.M{}}}
		fields := bson.M{}
		status := writer.Enrich(t.Context(), offlineAccounts(t, db), p, bson.M{"birthday": tc.birthday, "age": 1}, fields)
		if status != tc.status || fields["interfaceMode"] != nil || fields["gameSettings"] != nil || (fields["age"] != nil) != (tc.birthday == "1990-05-01") {
			t.Fatal(tc, fields, status)
		}
	}
	if status := writer.Enrich(t.Context(), offlineAccounts(t, testdb.Offline(t, testdb.Failure())), &base.Principal{User: bson.M{}}, bson.M{"birthday": "1990-05-01"}, bson.M{}); status != 503 {
		t.Fatal(status)
	}
	in := bson.M{"host": bson.M{"unreadCount": 2.0, "averageRating": 3.5, "personalityTraits": bson.A{bson.M{"id": "empath"}, bson.M{"id": "custom"}, bson.M{}, bson.M{"id": "custom", "label": "Original"}}}, "member": bson.M{}}
	host := doc(storedImpressions(in)["host"])
	traits := list(host["personalityTraits"])
	if host["unreadCount"] != int32(2) || host["averageRating"] != 3.5 || len(traits) != 2 || doc(traits[0])["label"] != "Empath" || doc(traits[1])["id"] != "custom" {
		t.Fatal(host)
	}
}

func TestProfileSaved(t *testing.T) {
	empty, w, fail := accountRows(), testdb.Written(1), testdb.Failure()
	affinity := accountRows(bson.M{"_id": "job", "version": 1, "pendingCounterTracked": true})
	for _, tc := range []struct {
		name, status, state      string
		register, extended, fail bool
		steps                    []bson.D
	}{
		{"preferences", "public", "A", true, false, true, []bson.D{fail}},
		{"notify", "friends only", "A", true, false, true, []bson.D{w, fail}},
		{"recompute", "public", "A", true, false, true, []bson.D{w, empty, fail}},
		{"reload", "onboarding", "A", true, false, true, []bson.D{empty, affinity, w, fail}},
		{"inactive", "public", "I", true, false, false, []bson.D{w, empty, affinity, w, empty, empty}},
		{"save experience", "public", "A", false, true, false, []bson.D{empty, affinity, w, empty, empty, w, empty, affinity, w}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			p := &base.Principal{User: bson.M{"userId": "u", "profileStatus": tc.status, "status": tc.state}}
			p.UserID = "u"
			got := bson.M{}
			err := (ProfileWriter{}).Saved(t.Context(), offlineAccounts(t, db), p, nil, got, tc.extended, tc.register)
			if (err != nil) != tc.fail || len(db.Commands) != len(tc.steps) || err == nil && (got["activities"] == nil || got["filterCount"] != nil || got["counterOverrides"] != nil || got["filterPreferences"] != nil) {
				t.Fatal(got, err, db.Commands)
			}
		})
	}
}
