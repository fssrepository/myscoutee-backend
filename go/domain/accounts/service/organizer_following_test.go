package service

import (
	"slices"
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestChangeFollowing(t *testing.T) {
	viewer := bson.M{"userId": "v", "blockedUserIds": bson.A{"hidden"}}
	empty, user, fail, w := accountRows(), accountRows(bson.M{"userId": "v"}), testdb.Failure(), testdb.Written(1)
	prior := accountRows(bson.M{"following": bson.D{{Key: "eventCount", Value: 3}, {Key: "organizerIds", Value: bson.A{"o"}}}})
	for _, tc := range []struct {
		id     string
		follow bool
		status int
		steps  []bson.D
	}{
		{" ", true, 400, nil}, {"v", true, 400, nil}, {"hidden", true, 404, nil},
		{"o", true, 404, []bson.D{empty}}, {"o", true, 503, []bson.D{fail}},
		{"o", false, 404, []bson.D{empty}}, {"o", false, 503, []bson.D{fail}},
		{"o", false, 503, []bson.D{accountRows(bson.M{"following": bson.M{"eventCount": "bad"}})}},
		{"o", true, 503, []bson.D{user, user, fail}}, {"o", true, 503, []bson.D{user, user, empty, fail}},
		{"o", false, 503, []bson.D{prior, fail}}, {"o", false, 409, slices.Repeat([]bson.D{prior, testdb.Written(0)}, 5)},
	} {
		db := testdb.Offline(t, tc.steps...)
		if _, status := ChangeFollowing(t.Context(), db.DB, viewer, tc.id, tc.follow); status != tc.status || len(db.Commands) != len(tc.steps) {
			t.Fatal(tc, status, db.Commands)
		}
	}
	db := testdb.Offline(t, prior, w)
	removed, status := ChangeFollowing(t.Context(), db.DB, viewer, "o", false)
	if status != 200 || removed["eventCountDelta"] != -3 || len(removed["organizerIds"].([]string)) != 0 || db.Commands[1].Lookup("updates", "0", "q", "following").Document().Index(0).Key() != "eventCount" {
		t.Fatal(removed, status, db.Commands)
	}
	const early = "2099-01-01T10:00:00Z"
	event := func(id, date string) bson.M {
		return bson.M{"creatorUserId": "o", "sourceId": id, "status": "A", "endAtIso": date}
	}
	events := testdb.Rows("events", event("a", "2099-05-01T00:00:00Z"), event("a", early), event("b", "2099-06-01T00:00:00Z"), bson.M{})
	for _, tc := range []struct {
		row   bson.D
		delta int
	}{{user, 2}, {prior, -1}} {
		db := testdb.Offline(t, user, tc.row, empty, empty, events, w)
		got, status := ChangeFollowing(t.Context(), db.DB, viewer, "o", true)
		if status != 200 || got["eventCount"] != 2 || got["eventCountDelta"] != tc.delta || got["nextExpiryAtIso"] != early || !slices.Equal(got["organizerIds"].([]string), []string{"o"}) {
			t.Fatal(got, status, db.Commands)
		}
	}
	ids := []string{"o"}
	for _, steps := range [][]bson.D{{empty, fail}, {empty, pendingCursor("events"), fail, w}} {
		if _, err := calculateFollowing(t.Context(), testdb.Offline(t, steps...).DB, "v", ids, ids, time.Now()); err == nil {
			t.Fatal(steps)
		}
	}
	if _, err := calculateFollowing(t.Context(), brokenAccountRow(t, empty, events), "v", ids, ids, time.Now()); err == nil {
		t.Fatal("expected invalid event")
	}
}

func TestFollowingRefresh(t *testing.T) {
	user, w, fail := accountRows(bson.M{"userId": "v"}), testdb.Written(1), testdb.Failure()
	for _, tc := range []struct {
		ids   []string
		steps []bson.D
		fail  bool
	}{
		{nil, nil, false}, {[]string{"o"}, []bson.D{fail}, true}, {[]string{"o"}, []bson.D{user, fail}, true}, {[]string{"o", "o"}, []bson.D{user, user, w}, false},
	} {
		if err := RefreshForOrganizers(t.Context(), testdb.Offline(t, tc.steps...).DB, tc.ids); (err != nil) != tc.fail {
			t.Fatal(tc, err)
		}
	}
	for _, success := range []bool{false, true} {
		db := testdb.Offline(t, fail)
		if success {
			db = testdb.Offline(t, user, w)
		}
		if err := RefreshForViewers(t.Context(), db.DB, []string{"v", "v"}); (err == nil) != success {
			t.Fatal(err)
		}
	}
}

func TestFollowedMembers(t *testing.T) {
	if got, err := FollowedMembers(t.Context(), nil, nil); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
	u := bson.M{"userId": "v", "following": bson.M{"organizerIds": bson.A{"a", "b", "c", "d"}}}
	if _, err := FollowedMembers(t.Context(), testdb.Offline(t, testdb.Failure()).DB, u); err == nil {
		t.Fatal("expected lookup error")
	}
	db := testdb.Offline(t, accountRows(bson.M{"userId": "b", "name": "Beta"}, bson.M{"userId": "c"}, bson.M{"userId": "d", "images": bson.A{}}, bson.M{"userId": "a", "name": "alpha", "images": bson.A{"image"}}))
	selected := testdb.Offline(t, accountRows(bson.M{"userId": "b"}))
	if _, err := FollowedMembers(t.Context(), selected.DB, u, "b"); err != nil {
		t.Fatal(err)
	}
	query := selected.Commands[0].Lookup("filter").Document()
	if query.Lookup("userId", "$in", "0").StringValue() != "b" || query.Lookup("$and", "1", "userId", "$in", "0").StringValue() != "a" {
		t.Fatal(query)
	}
	got, err := FollowedMembers(t.Context(), db.DB, u)
	if err != nil || len(got) != 4 || got[0]["id"] != "a" || got[0]["avatarUrl"] != "image" || got[1]["id"] != "b" || got[2]["id"] != "c" || got[3]["id"] != "d" {
		t.Fatal(got, err)
	}
}
