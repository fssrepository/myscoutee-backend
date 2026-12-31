package service

import (
	"github.com/fssrepository/myscoutee-backend/go/domain/content/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"testing"
)

func modRows(rows ...bson.M) bson.D { return testdb.Rows(moderationItems, rows...) }
func modValue(v any) bson.D         { return bson.D{{Key: "ok", Value: 1}, {Key: "value", Value: v}} }
func modState(pending ...bson.M) bson.D {
	return testdb.Rows(moderationStates, bson.M{"_id": "global", "revision": int64(2), "settings": bson.M{"enabled": true}, "counts": bson.M{"feed": bson.M{"under-review": 2}, "event": bson.M{"under-review": 1}}, "pending": pending})
}
func fullQueue() bson.D {
	rows := make([]bson.M, 100)
	for i := range rows {
		rows[i] = bson.M{"commandId": "other"}
	}
	return modState(rows...)
}

func TestModerationPage(t *testing.T) {
	fail, empty := testdb.Failure(), modRows()
	for _, tc := range []struct {
		cat, status string
		steps       []bson.D
		code        int
	}{
		{"all", "bad", nil, 400}, {"group", "accepted", nil, 400}, {"bad", "blocked", nil, 400},
		{"event", "accepted", []bson.D{fail}, 503}, {"asset", "rejected", []bson.D{empty, fail}, 503}, {"feed", "blocked", []bson.D{empty, empty}, 200},
	} {
		if _, code := ModerationPage(t.Context(), testdb.Offline(t, tc.steps...).DB, "custom", tc.cat, tc.status, "", 2); code != tc.code {
			t.Fatal(tc, code)
		}
	}
	for cat, total := range map[string]int64{"feed": 2, "all": 3} {
		db := testdb.Offline(t, modRows(bson.M{"_id": "a"}, bson.M{"_id": "b"}), modState())
		got, code := ModerationPage(t.Context(), db.DB, "", cat, "under-review", "0", 1)
		if code != 200 || got["nextCursor"] != "a" || got["total"] != total || got["snapshot"].(bson.M)["pendingCount"] != int64(3) || got["items"].([]bson.M)[0]["id"] != "a" {
			t.Fatal(got, code)
		}
	}
}

func TestModerationSettings(t *testing.T) {
	type settings = dto.ModerationSettings
	for _, s := range []*settings{nil, {DelayMinutes: -1}, {DelayMinutes: 43201}, {}, {Categories: []string{"invalid"}}} {
		if _, code := SaveModerationSettings(t.Context(), nil, "", dto.SaveSettings{Settings: s}); code != 400 {
			t.Fatal(s, code)
		}
	}
	for _, tc := range []struct {
		group  string
		reply  bson.D
		status int
	}{{"", modValue(nil), 409}, {"", testdb.DuplicateKey(), 409}, {"", testdb.Failure(), 503}, {"myscoutee-work", modValue(bson.M{"revision": 3}), 200}} {
		db := testdb.Offline(t, tc.reply)
		q := dto.SaveSettings{Settings: &settings{Categories: []string{"group", "group", "feed"}}, ExpectedRevision: 2}
		got, code := SaveModerationSettings(t.Context(), db.DB, tc.group, q)
		if code != tc.status || len(q.Settings.Categories) != 2 || code == 200 && got["revision"] != int64(3) {
			t.Fatal(got, code)
		}
	}
}

func TestModerationDetail(t *testing.T) {
	fail, empty, source := testdb.Failure(), modRows(), modRows(bson.M{"_id": "a", "sourceId": "e", "assetId": "a", "ownerUserId": "u"})
	for _, tc := range []struct {
		id     string
		reply  bson.D
		status int
	}{{"id", fail, 503}, {"id", empty, 404}, {"group:g", fail, 503}, {"id", modRows(bson.M{}), 404}} {
		if _, code := ModerationDetail(t.Context(), testdb.Offline(t, tc.reply).DB, "", tc.id); code != tc.status {
			t.Fatal(tc, code)
		}
	}
	for _, tc := range []struct {
		category string
		reply    bson.D
		code     int
		present  bool
	}{
		{"group", fail, 503, false}, {"asset", fail, 503, false}, {"asset", empty, 200, false}, {"asset", source, 200, true},
		{"event", fail, 503, false}, {"event", empty, 404, false}, {"event", source, 200, true},
		{"feed", fail, 503, false}, {"feed", empty, 404, false}, {"feed", source, 200, true},
	} {
		db := testdb.Offline(t, modRows(bson.M{"category": tc.category, "sourceId": "a", "ownerUserId": "u"}), tc.reply)
		got, code := ModerationDetail(t.Context(), db.DB, "g", "item")
		if code != tc.code || code == 200 && (got != nil) != tc.present {
			t.Fatal(tc, got, code)
		}
	}
}
