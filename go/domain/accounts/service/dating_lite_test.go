package service

import (
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/fssrepository/myscoutee-backend/go/domain/accounts/dto"
	base "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
)

func TestDatingProfileModeAndVisibility(t *testing.T) {
	for _, tc := range []struct{ status, visibility string }{
		{"A", "public"}, {"F", "friends only"}, {"I", "inactive"},
	} {
		t.Run(tc.visibility, func(t *testing.T) {
			user := bson.M{"userId": "actor", "status": tc.status}
			p := base.Principal{User: user}
			for _, mode := range []string{"", "advanced", "lite"} {
				if mode != "" {
					user["interfaceMode"] = mode
				}
				want := "lite"
				if mode == "advanced" {
					want = mode
				}
				profile := p.Profile("actor")
				if profile["interfaceMode"] != want || profile["profileStatus"] != tc.visibility {
					t.Errorf("mode %q, got %v / %v", mode, profile["interfaceMode"], profile["profileStatus"])
				}
			}
		})
	}
}

func TestDatingMenuCountsEventChatsAndContactRequestsOnlyOnTheirOwnButtons(t *testing.T) {
	for _, mode := range []string{"lite", "advanced"} {
		user := bson.M{"interfaceMode": mode, "profileStatus": "friends only", "contactRequestsPending": 3,
			"activities": bson.M{"chats": 4, "chat": bson.M{"event": 4}, "contacts": 6, "notifications": 8}}
		menu := menuCounters(user, user, activities(user))
		if menu["contactRequestsPending"] != 3 || doc(menu["chat"])["event"] != 4 || doc(menu["menuCounters"])["datingAdvanced"] != 0 {
			t.Errorf("%s counters = %v", mode, menu)
		}
		a := doc(user["activities"])
		a["chats"] = 6
		a["game"] = 121
		a["event"] = bson.M{"all": 3, "active": 3}
		a["feedbackCounts"] = bson.M{"pending": 1, "ownEvents": 2, "feedbacked": 5}
		menu = menuCounters(user, user, activities(user))
		if got := doc(menu["menuCounters"])["datingAdvanced"]; got != 6 {
			t.Errorf("%s advanced = %v, want 3 events + 3 feedback", mode, got)
		}
	}
}

func TestDatingMenuCountsAccountAssetsAndTicketsOnce(t *testing.T) {
	account := bson.M{"activities": bson.M{"cars": 1, "accommodation": 2, "supplies": 3, "tickets": 4},
		"menuCounters": bson.M{"groups_hosting": 6, "groups_participation": 2}}
	for _, u := range []bson.M{account, {"accountUserId": "owner", "activities": bson.M{"cars": 50}}} {
		counters := menuCounters(u, account, activities(u))
		if doc(counters["asset"])["all"] != 6 || doc(counters["menuCounters"])["datingAdvanced"] != 18 {
			t.Errorf("unexpected menu totals %v", counters)
		}
	}
}

func TestDatingFiltersUseSavedDetailsAndInclusiveLimits(t *testing.T) {
	user := bson.M{"age": int32(30), "height": "175 cm", "gender": "man", "languages": bson.A{"English", "Hungarian"},
		"profileDetails": bson.A{bson.M{"rows": bson.A{bson.M{"labelKey": "profile.gender", "value": "woman"}, bson.M{"labelKey": "profile.details.interest", "value": "Travel, Music"}, bson.M{"labelKey": "profile.details.pets", "value": "Cat"}}}}}
	for _, tc := range []struct {
		name   string
		filter dto.UserGameFilterPreferences
		want   bool
	}{
		{"inclusive", dto.UserGameFilterPreferences{AgeMin: new(int32(30)), HeightMaxCm: new(int32(175)), Languages: []string{"hungarian"}, Interests: []string{"music"}, Genders: []string{"woman"}}, true},
		{"age", dto.UserGameFilterPreferences{AgeMax: new(int32(29))}, false},
		{"height", dto.UserGameFilterPreferences{HeightMinCm: new(int32(176))}, false},
		{"stored gender takes priority", dto.UserGameFilterPreferences{Genders: []string{"man"}}, false},
		{"pet mismatch", dto.UserGameFilterPreferences{Pets: []string{"dog"}}, false},
		{"missing detail", dto.UserGameFilterPreferences{Smoking: []string{"never"}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := matchesGameFilters(user, &tc.filter); got != tc.want {
				t.Fatalf("match = %t, want %t", got, tc.want)
			}
		})
	}
}

func TestPersonalBlockCounterIsPrivateAndChangesRealtimeCursor(t *testing.T) {
	a := bson.M{"userId": "a", "contactRequestsPending": 2}
	b := bson.M{"userId": "b"}
	before := realtimeCursor(a, menuCounters(a, a, activities(a)), "", "")
	a["blockedUserIds"] = bson.A{"b"}
	menu := menuCounters(a, a, activities(a))
	if menu["blockedCount"] != 1 || menu["contactRequestsPending"] != 2 || menuCounters(b, b, activities(b))["blockedCount"] != 0 {
		t.Fatal(menu)
	}
	if before == realtimeCursor(a, menu, before, "") {
		t.Fatal("cursor ignored changed block count")
	}
	if _, ok := doc(GameCard(a)["activities"])["blockedCount"]; ok {
		t.Fatal("block count on public card")
	}
}

func TestGameCardsMeetAgainOnly(t *testing.T) {
	settings := bson.M{"enabled": true, "newContacts": false, "met": true}
	viewer := bson.M{"userId": "me", "profileStatus": "public", "gameSettings": settings}
	for _, mode := range []string{"single", "friends-in-common", "separated-friends", "outside-network"} {
		page, err := QueryCards(t.Context(), nil, viewer, dto.UserGameCardsQueryRequest{Mode: mode})
		if err != nil || len(page.CardUserIDs)+len(page.SocialCards) != 0 {
			t.Fatal(mode, page, err)
		}
	}
	delete(viewer, "gameSettings")
	db := testdb.Offline(t, testdb.Rows("users", bson.M{"userId": "them", "profileStatus": "public", "gameSettings": settings}))
	s, err := loadGameStack(t.Context(), db.DB, viewer, true)
	if err != nil || len(s.users) != 0 || len(db.Commands) != 1 {
		t.Fatal(s, err)
	}
}

func TestGameSettingsAndDiscovery(t *testing.T) {
	defaults := gameSettings(nil)
	if defaults["enabled"] != true || defaults["newContacts"] != true || defaults["met"] != false || defaults["excludeAfterSecondMeeting"] != false {
		t.Fatal(defaults)
	}
	viewer := bson.M{"userId": "actor", "gameSettings": bson.M{"enabled": false, "newContacts": false, "met": false, "excludeAfterSecondMeeting": true}}
	for _, visibility := range []string{"public", "friends only", "inactive", "public"} {
		viewer["profileStatus"] = visibility
		settings := gameSettings(viewer)
		if settings["enabled"] != false || settings["newContacts"] != false || settings["met"] != false || settings["excludeAfterSecondMeeting"] != true {
			t.Fatal(settings)
		}
		for _, mode := range []string{"single", "friends-in-common", "separated-friends", "outside-network"} {
			page, err := QueryCards(t.Context(), nil, viewer, dto.UserGameCardsQueryRequest{Mode: mode})
			if err != nil || page.FilterCount != 0 || len(page.CardUserIDs)+len(page.SocialCards) != 0 {
				t.Fatal(mode, page, err)
			}
		}
	}
	db := testdb.Offline(t, testdb.Rows("users"))
	if _, err := loadGameStack(t.Context(), db.DB, bson.M{"userId": "me"}, true); err != nil || len(db.Commands) != 1 || db.Commands[0].Lookup("filter", "gameSettings.enabled", "$ne").Boolean() || db.Commands[0].Lookup("filter", "gameSettings.newContacts", "$ne").Boolean() {
		t.Fatal(db.Commands, err)
	}
}
