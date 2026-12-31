package service

import (
	"slices"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/fssrepository/myscoutee-base/server/go/domain/chat/dto"
)

func TestContactSaveNormalizesDuplicateAndEmptyEntries(t *testing.T) {
	input := []dto.NavigatorContact{
		{}, {UserID: " member ", Name: "Old"}, {ID: "second"},
		{ID: "member", Name: " New ", Gender: "woman", Methods: []dto.NavigatorContactMethod{
			{Type: "email", Value: " "}, {Type: "unknown", Value: " 123 "}, {Type: " email ", ID: "stable", Value: " a@example.org "},
		}},
	}
	rows := normalizeContacts(input, "now")
	if len(rows) != 2 || rows[0].ID != "member" || rows[0].Name != "New" || rows[0].Gender != "woman" || rows[1].Name != "Contact" || rows[1].UpdatedAtISO != "now" {
		t.Fatalf("contacts %+v", rows)
	}
	methods := rows[0].Methods
	if len(methods) != 2 || methods[0].ID == "" || methods[0].Type != "phone" || methods[0].Value != "123" || methods[1].ID != "stable" || methods[1].Type != "email" || methods[1].Value != "a@example.org" {
		t.Fatalf("methods %+v", methods)
	}
}

func TestPersonalBlockHidesContactDetailsAndExperiences(t *testing.T) {
	a := bson.M{"userId": "a", "blockedUserIds": bson.A{"b"}}
	b := bson.M{"userId": "b", "name": "Private"}
	for _, pair := range [][2]bson.M{{a, b}, {b, a}} {
		db := testdb.Offline(t, testdb.Rows("users", pair[1]))
		result, err := ContactProfile(t.Context(), db.DB, pair[0], pair[1]["userId"].(string))
		if err != nil || result["user"] != nil || len(result["experiences"].(bson.A)) != 0 || len(db.Commands) != 1 {
			t.Fatalf("profile %v, error %v, reads %d", result, err, len(db.Commands))
		}
	}
}

func TestPersonalBlockFiltersHomeBeforeLoadingProfiles(t *testing.T) {
	db := testdb.Offline(t, testdb.Rows("users"))
	_, err := loadGameStack(t.Context(), db.DB, bson.M{"userId": "a", "blockedUserIds": bson.A{"b"}}, true)
	if err != nil || len(db.Commands) != 1 {
		t.Fatalf("reads %d, error %v", len(db.Commands), err)
	}
	filter := db.Commands[0].Lookup("filter").Document()
	if filter.Lookup("blockedUserIds", "$ne").StringValue() != "a" || filter.Lookup("userId", "$nin").Array().Index(0).StringValue() != "b" {
		t.Fatal(filter)
	}
}

func TestContactVisibilityPreservesPrivateEntriesOnSave(t *testing.T) {
	exclusions := testdb.Rows("users", bson.M{"userId": "me", "blockedUserIds": bson.A{"out"}}, bson.M{"userId": "in"})
	rows := bson.M{"contacts": bson.A{bson.M{"id": "a", "userId": "out"}, bson.M{"id": "b", "userId": "in"}, bson.M{"id": "manual"}}}
	book := testdb.Rows("navigatorContacts", rows)
	db := testdb.Offline(t, book, exclusions, exclusions, book, bson.D{{Key: "ok", Value: 1}, {Key: "value", Value: rows}}, testdb.Written(1))
	visible, err := NavigatorContacts(t.Context(), db.DB, "me")
	if err != nil || len(visible) != 1 || visible[0].ID != "manual" {
		t.Fatalf("load %v, %v", visible, err)
	}
	saved, err := SaveContacts(t.Context(), db.DB, "me", append(visible, dto.NavigatorContact{UserID: "out"}), "")
	if err != nil || len(saved) != 1 || saved[0].ID != "manual" {
		t.Fatalf("save %v, %v", saved, err)
	}
	written := db.Commands[4].Lookup("update", "$set", "contacts").Array()
	if written.Index(1).Document().Lookup("id").StringValue() != "a" || written.Index(2).Document().Lookup("id").StringValue() != "b" ||
		db.Commands[5].Lookup("updates", "0", "u", "0", "$set", "activities", "$mergeObjects", "1", "contacts").AsInt64() != 1 {
		t.Fatal(db.Commands)
	}
}

func TestContactVisibilityAfterDeleteCountsOnlyOwnersVisibleRows(t *testing.T) {
	after := bson.D{{Key: "ok", Value: 1}, {Key: "value", Value: bson.M{"contacts": bson.A{bson.M{"id": "a", "userId": "hidden"}}}}}
	db := testdb.Offline(t, testdb.Rows("users", bson.M{"userId": "hidden"}), after, testdb.Written(1))
	rows, err := SaveContacts(t.Context(), db.DB, "owner", nil, "entry")
	if err != nil || len(rows) != 0 || len(db.Commands) != 3 {
		t.Fatalf("delete: %v, %v, %v", rows, err, db.Commands)
	}
	counter := db.Commands[2]
	if counter.Lookup("update").StringValue() != "users" || counter.Lookup("updates", "0", "q", "userId").StringValue() != "owner" ||
		counter.Lookup("updates", "0", "u", "0", "$set", "activities", "$mergeObjects", "1", "contacts").AsInt64() != 0 {
		t.Fatal(counter)
	}
}

func TestFollowOrganizerRespectsBothBlockDirections(t *testing.T) {
	user := bson.M{"userId": "viewer", "blockedUserIds": bson.A{"out"}}
	db := testdb.Offline(t, testdb.Rows("users"))
	for _, id := range []string{"out", "in"} {
		if _, code := ChangeFollowing(t.Context(), db.DB, user, id, true); code != 404 {
			t.Fatal(id, code)
		}
	}
	if len(db.Commands) != 1 || db.Commands[0].Lookup("filter", "blockedUserIds", "$ne").StringValue() != "viewer" {
		t.Fatal(db.Commands)
	}
}

func TestContactStorageErrors(t *testing.T) {
	fail, empty := testdb.Failure(), accountRows()
	book := accountRows(bson.M{"contacts": bson.A{bson.M{"id": "a"}}})
	for _, tc := range []struct {
		id    string
		steps []bson.D
		fail  bool
	}{{"", nil, false}, {"u", []bson.D{empty}, false}, {"u", []bson.D{fail}, true}, {"u", []bson.D{book, fail}, true}} {
		rows, err := NavigatorContacts(t.Context(), testdb.Offline(t, tc.steps...).DB, tc.id)
		if len(rows) != 0 || (err != nil) != tc.fail {
			t.Fatal(rows, err)
		}
	}
	for _, tc := range []struct {
		id, remove string
		steps      []bson.D
		fail       bool
	}{{"", "", nil, false}, {"u", " ", nil, false}, {"u", "", []bson.D{fail}, true}, {"u", "", []bson.D{accountRows(bson.M{"userId": "a"}), fail}, true}, {"u", "", []bson.D{empty, fail}, true}} {
		rows, err := SaveContacts(t.Context(), testdb.Offline(t, tc.steps...).DB, tc.id, nil, tc.remove)
		if len(rows) != 0 || (err != nil) != tc.fail {
			t.Fatal(rows, err)
		}
	}
	rows := normalizeContacts([]dto.NavigatorContact{{ID: "a"}, {ID: "a", Methods: []dto.NavigatorContactMethod{{Value: "123"}}}}, "")
	if len(rows) != 2 || rows[1].Methods[0].ID != "" {
		t.Fatal(rows)
	}
}

func TestRefreshContactCounts(t *testing.T) {
	user := accountRows(bson.M{"userId": "a"})
	book := accountRows(bson.M{"contacts": bson.A{bson.M{"userId": "b"}, bson.M{"id": "manual"}}})
	hidden := accountRows(bson.M{"userId": "b"})
	w := testdb.Written(1)
	steps := []bson.D{user, user, w, book, hidden, w, accountRows()}
	for i := range steps {
		trial := append(slices.Clone(steps[:i]), testdb.Failure())
		if err := RefreshContactCounts(t.Context(), testdb.Offline(t, trial...).DB, "a", "b"); err == nil {
			t.Fatal(i)
		}
	}
	db := testdb.Offline(t, steps...)
	if err := RefreshContactCounts(t.Context(), db.DB, "a", "b"); err != nil {
		t.Fatal(err)
	}
	if db.Commands[5].Lookup("updates", "0", "u", "0", "$set", "activities", "$mergeObjects", "1", "contacts").Int32() != 1 {
		t.Fatal(db.Commands)
	}
}

func TestContactProfilePrivacy(t *testing.T) {
	const work = "profile.experience.workplace"
	const school = "profile.experience.school"
	details := bson.A{nil, bson.M{"rows": bson.A{nil, bson.M{"labelKey": "fixed"}, bson.M{"labelKey": "profile.details.name", "privacy": "Public"}, bson.M{"labelKey": "profile.profession", "privacy": "Public"}, bson.M{"labelKey": work, "privacy": "Friends"}, bson.M{"labelKey": school}, bson.M{"labelKey": school}}}}
	record := accountRows(bson.M{"userId": "u", "profileDetails": details})
	entries := accountRows(bson.M{"entries": bson.A{bson.M{"type": "Workspace"}, bson.M{"type": "School"}, bson.M{"type": "Online Session"}}})
	empty, fail := accountRows(), testdb.Failure()
	for _, tc := range []struct {
		actor  string
		steps  []bson.D
		hidden []string
		n      int
	}{
		{"u", []bson.D{record, empty, entries}, nil, 3},
		{"", []bson.D{record, empty, entries}, []string{work, school}, 1},
		{"peer", []bson.D{record, empty, empty, entries}, []string{work, school}, 1},
		{"peer", []bson.D{record, accountRows(bson.M{"_id": "pair"}), empty, entries}, []string{school}, 2},
	} {
		db := testdb.Offline(t, tc.steps...)
		out, err := ContactProfile(t.Context(), db.DB, bson.M{"userId": tc.actor}, "u")
		if err != nil || out["user"] == nil || !slices.Equal(out["hiddenFields"].([]string), tc.hidden) || len(list(out["experiences"])) != tc.n {
			t.Fatal(tc.actor, out, err)
		}
	}
	for _, tc := range []struct {
		target string
		steps  []bson.D
		fail   bool
	}{{"", nil, false}, {"u", []bson.D{empty}, false}, {"u", []bson.D{fail}, true}, {"u", []bson.D{record, fail}, true}, {"u", []bson.D{record, empty, fail}, true}, {"u", []bson.D{record, empty, empty, fail}, true}} {
		out, err := ContactProfile(t.Context(), testdb.Offline(t, tc.steps...).DB, bson.M{"userId": "peer"}, tc.target)
		if out["user"] != nil || (err != nil) != tc.fail {
			t.Fatal(out, err)
		}
	}
}
