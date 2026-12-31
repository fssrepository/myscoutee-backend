package service

import (
	"slices"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestFeedCounters(t *testing.T) {
	fail, empty, user := testdb.Failure(), testdb.Rows("users"), testdb.Rows("users", bson.M{"userId": "u"})
	saved := testdb.Rows("users", bson.M{"feedCounters": bson.M{"revision": int64(4), "_class": "legacy", "counts": bson.M{"accepted": 3, "under-review": 0, "rejected": 0, "blocked": 0}}})
	for _, reply := range []bson.D{empty, user, saved} {
		got, err := feedCounts(t.Context(), testdb.Offline(t, reply).DB, "u")
		if err != nil || got["counts"] == nil || got["_class"] != nil {
			t.Fatal(got, err)
		}
	}
	w := testdb.Written(1)
	groups := testdb.Rows("posts", bson.M{"_id": "accepted", "n": 3}, bson.M{"_id": "other", "n": 2})
	for _, tc := range []struct {
		name     string
		steps    []bson.D
		revision int64
	}{
		{"missing", []bson.D{empty}, 0}, {"unchanged", []bson.D{saved, groups}, 4},
		{"first", []bson.D{user, groups, w}, 1}, {"retry", []bson.D{user, groups, testdb.Written(0), saved, empty, w}, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			got, status := refreshFeedCounts(t.Context(), db.DB, "u")
			if status != 200 || got["revision"] != tc.revision || got["_class"] != nil || len(db.Commands) != len(tc.steps) {
				t.Fatal(got, status, db.Commands)
			}
			if tc.revision == 5 && db.Commands[5].Lookup("updates", "0", "q", "feedCounters.revision").Int64() != 4 {
				t.Fatal(db.Commands)
			}
		})
	}
	for _, steps := range [][]bson.D{{fail}, {user, fail}, {user, testdb.Rows("posts", bson.M{"n": "bad"})}, {saved, empty, fail}, slices.Repeat([]bson.D{user, groups, testdb.Written(0)}, 8)} {
		db := testdb.Offline(t, steps...)
		if _, status := refreshFeedCounts(t.Context(), db.DB, "u"); status != 503 || len(db.Commands) != len(steps) {
			t.Fatal(status, len(db.Commands))
		}
	}
	for _, tc := range []struct {
		reply  bson.D
		status int
	}{{w, 200}, {fail, 503}} {
		db := testdb.Offline(t, tc.reply, empty)
		_, status := projectFeed(t.Context(), db.DB, bson.M{"sourceId": "p", "ownerUserId": "u", "version": 5, "status": "blocked", "deleted": true})
		if status != tc.status || db.Commands[0].Lookup("updates", "0", "q", "$or", "0", "moderationVersion", "$lte").Int32() != 5 {
			t.Fatal(status, db.Commands)
		}
	}
}
