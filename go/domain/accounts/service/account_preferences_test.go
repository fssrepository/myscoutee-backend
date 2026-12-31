package service

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/accounts/document"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func brokenAccountRow(t *testing.T, replies ...bson.D) *mongo.Database {
	db := testdb.Offline(t, replies...)
	registry := bson.NewRegistry()
	registry.RegisterTypeDecoder(reflect.TypeFor[bson.M](), bson.ValueDecoderFunc(func(bson.DecodeContext, bson.ValueReader, reflect.Value) error {
		return errors.New("invalid account row")
	}))
	return db.DB.Client().Database("test", options.Database().SetRegistry(registry))
}

func TestRefreshSupportCounters(t *testing.T) {
	users := accountRows(bson.M{}, bson.M{"userId": "a", "workspaceGroupId": "g"}, bson.M{"userId": "b", "workspaceGroupId": "g"})
	counts := testdb.Rows("chats", bson.M{"_id": "pending", "count": 2}, bson.M{"_id": "blocked", "count": 1})
	w, fail := testdb.Written(2), testdb.Failure()
	for _, steps := range [][]bson.D{{fail}, {pendingCursor("users"), fail, w}, {users, fail}, {users, counts, fail}} {
		if err := RefreshSupportCounters(t.Context(), testdb.Offline(t, steps...).DB); err == nil {
			t.Fatal(steps)
		}
	}
	if err := RefreshSupportCounters(t.Context(), brokenAccountRow(t, users)); err == nil {
		t.Fatal("expected decode failure")
	}
	db := testdb.Offline(t, users, counts, w)
	if err := RefreshSupportCounters(t.Context(), db.DB); err != nil {
		t.Fatal(err)
	}
	update := db.Commands[2].Lookup("updates", "0").Document()
	if update.Lookup("u", "$set", "activities.chat.supportCases.all").Int32() != 3 || update.Lookup("q", "userId", "$in", "1").StringValue() != "b" || db.Commands[1].Lookup("pipeline", "0", "$match", "supportBaseGroupId").StringValue() != "g" {
		t.Fatal(db.Commands)
	}
}

func TestPageFilter(t *testing.T) {
	const page = "event-explore"
	type filters = document.EventExploreFilters
	for _, tc := range []struct {
		key   string
		value *filters
	}{{"other", nil}, {page, &filters{Mode: "other"}}, {page, &filters{Topic: strings.Repeat("x", 201)}}} {
		if _, err := PageFilter(t.Context(), testdb.Offline(t).DB, "u", tc.key, tc.value); err != ErrPageFilter {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		reply bson.D
		topic string
		fail  bool
	}{{accountRows(), "", false}, {accountRows(bson.M{"filters": bson.M{"topic": "coffee"}}), "coffee", false}, {testdb.Failure(), "", true}} {
		got, err := PageFilter(t.Context(), testdb.Offline(t, tc.reply).DB, "u", page, nil)
		if (err != nil) != tc.fail || err == nil && got.Topic != tc.topic {
			t.Fatal(got, err)
		}
	}
	db := testdb.Offline(t, testdb.Written(1))
	if _, err := PageFilter(t.Context(), db.DB, "u", page, &filters{Topic: " jazz ", Mode: " Mingle ", FollowedOnly: true, FollowedOrganizerIDs: []string{"host"}}); err != nil {
		t.Fatal(err)
	}
	v := db.Commands[0].Lookup("updates", "0", "u", "$set", "filters").Document()
	if v.Lookup("topic").StringValue() != "jazz" || v.Lookup("mode").StringValue() != "Mingle" || v.Lookup("followedOrganizerIds", "0").StringValue() != "host" {
		t.Fatal(v)
	}
}

func TestExperienceEntries(t *testing.T) {
	entries := bson.A{"bad", bson.M{"_id": "old", "type": "School", "dateTo": "2020"}, bson.M{"id": "new", "type": "other"}, bson.M{}}
	for _, tc := range []struct {
		reply bson.D
		n     int
		fail  bool
	}{{testdb.Failure(), 0, true}, {accountRows(), 0, false}, {accountRows(bson.M{"entries": entries}), 3, false}} {
		got, err := Experiences(t.Context(), testdb.Offline(t, tc.reply).DB, "u")
		if (err != nil) != tc.fail || len(got) != tc.n {
			t.Fatal(got, err)
		}
	}
	u := bson.M{"userId": "u"}
	if _, err := SaveExperiences(t.Context(), testdb.Offline(t, testdb.Failure()).DB, u, entries); err == nil {
		t.Fatal("expected write error")
	}
	db := testdb.Offline(t, testdb.Written(1), accountRows(), accountRows(bson.M{"_id": "job", "version": 1, "pendingCounterTracked": true}), testdb.Written(1))
	got, err := SaveExperiences(t.Context(), db.DB, u, entries)
	if err != nil || len(got) != 3 || doc(got[0])["id"] != "old" || doc(got[0])["type"] != "School" || doc(got[0])["dateTo"] != "2020" || doc(got[1])["type"] != "Workspace" || doc(got[1])["dateTo"] != "Present" || !strings.HasPrefix(text(doc(got[2]), "id"), "exp-") {
		t.Fatal(got, err)
	}
}
