package service

import (
	"slices"
	"strings"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/content/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	media "github.com/fssrepository/myscoutee-base/server/go/domain/media/dto"
	"go.mongodb.org/mongo-driver/v2/bson"
)

const feedID = "12345678-0000-0000-0000-000000000000"
const feedDate = "2026-01-02T00:00:00Z"

func feedViewer() bson.M {
	return bson.M{"userId": "editor", "locationCoordinates": bson.M{"latitude": int(40), "longitude": int64(30)}}
}
func feedRows(rows ...bson.M) bson.D { return testdb.Rows("photoFeedPosts", rows...) }
func feedOptions() bson.D {
	return testdb.Rows("events", bson.M{"sourceId": "a", "location": "Berlin", "status": "A"}, bson.M{"sourceId": "b", "status": "A"})
}

func TestFeedPaging(t *testing.T) {
	u := feedViewer()
	for _, raw := range []string{"x", "a|b", "a|b|c", "-1|x|x", "5001|x|x", "0|x|x", "0|bad|" + feedID} {
		if _, ok := parseFeedCursor(raw); ok {
			t.Fatal(raw)
		}
	}
	next := "3|" + feedDate + "|" + feedID
	if c, ok := parseFeedCursor(next); !ok || c.Bucket != 3 || c.ID != feedID {
		t.Fatal(c, ok)
	}
	fail, empty := testdb.Failure(), feedRows()
	distinct := bson.D{{Key: "ok", Value: 1}, {Key: "values", Value: bson.A{}}}
	for _, tc := range []struct {
		q      dto.FeedSync
		sync   bool
		steps  []bson.D
		status int
	}{
		{dto.FeedSync{}, false, nil, 400}, {dto.FeedSync{Status: "seen", Cursor: "bad"}, false, nil, 400}, {dto.FeedSync{Status: "seen"}, true, nil, 400},
		{dto.FeedSync{Status: "public"}, true, nil, 400}, {dto.FeedSync{Status: "public"}, false, []bson.D{fail}, 503},
		{dto.FeedSync{Status: "seen"}, false, []bson.D{distinct, fail}, 503}, {dto.FeedSync{Status: "seen"}, false, []bson.D{distinct, empty, fail}, 503},
		{dto.FeedSync{Status: "seen"}, false, []bson.D{distinct, empty, empty}, 200},
	} {
		if _, code := FeedPage(t.Context(), testdb.Offline(t, tc.steps...).DB, u, tc.q, tc.sync); code != tc.status {
			t.Fatal(tc, code)
		}
	}
	if _, code := FeedPage(t.Context(), nil, nil, dto.FeedSync{Status: "public"}, false); code != 400 {
		t.Fatal(code)
	}
	for _, steps := range [][]bson.D{{fail}, {distinct, fail}} {
		if _, code := SaveFeedSeen(t.Context(), testdb.Offline(t, steps...).DB, u, []string{feedID}, 1); code != 503 {
			t.Fatal(code)
		}
	}
	ids := []string{feedID, feedID}
	if _, code := SaveFeedSeen(t.Context(), nil, u, ids, 1); code != 400 {
		t.Fatal(code)
	}
	if got, code := SaveFeedSeen(t.Context(), testdb.Offline(t, distinct, empty).DB, u, ids, 2); code != 200 || !slices.Equal(got, ids[:1]) {
		t.Fatal(got, code)
	}
	u["feedCounters"] = bson.M{"revision": 7, "counts": bson.M{"accepted": 4}}
	posts := feedRows(bson.M{"_id": feedID, "createdAtIso": feedDate, "distanceBucket": int32(3)}, bson.M{})
	got, code := FeedPage(t.Context(), testdb.Offline(t, posts).DB, u, dto.FeedSync{Status: "accepted", PageSize: 1}, false)
	if code != 200 || got.Total != 4 || len(got.Items) != 1 || *got.NextCursor != next || got.Context["revision"] != 7 {
		t.Fatal(got, code)
	}
}

func TestFeedEvents(t *testing.T) {
	for _, tc := range []struct {
		cursor string
		reply  bson.D
		code   int
		id     string
	}{{"", testdb.Failure(), 503, ""}, {"missing", feedOptions(), 400, ""}, {"", feedOptions(), 200, "a"}, {"a", feedOptions(), 200, "b"}, {"b", feedOptions(), 200, ""}} {
		p, code := FeedEvents(t.Context(), testdb.Offline(t, tc.reply).DB, feedViewer(), 1, tc.cursor)
		if code != tc.code || (p.NextCursor != nil) != (tc.id == "a") || tc.id != "" && (len(p.Items) != 1 || p.Items[0].Event.ID != tc.id || p.Total != 2) {
			t.Fatal(p, code)
		}
	}
}

func TestFeedImages(t *testing.T) {
	for _, ref := range []string{"bad", "bad?key=value", "/media/public?k=a", oldImage + "&x=y", "/media/private?key=private/images/other/image/x/original"} {
		if validFeedImage(ref, "editor") {
			t.Fatal(ref)
		}
	}
	if !validFeedImage("/media/private?key=private/images/editor/image/x/original", "editor") {
		t.Fatal("owned upload")
	}
	for _, q := range []dto.FeedCreate{
		{}, {ImageURLs: make([]string, 6)}, {ImageURLs: []string{"invalid"}}, {ImageURLs: []string{oldImage, oldImage}}, {ImageURLs: []string{oldImage}},
		{ImageURLs: []string{oldImage}, ImageDetails: map[string]media.ImageDetailsDTO{oldImage: {Event: &media.ImageEventReference{}}}},
		{ImageURLs: []string{oldImage}, ImageDetails: map[string]media.ImageDetailsDTO{oldImage: {Caption: strings.Repeat("x", 41)}}},
	} {
		if _, code := feedDetails(t.Context(), nil, feedViewer(), q); code != 400 {
			t.Fatal(q, code)
		}
	}
}

func TestCreateFeedPost(t *testing.T) {
	u := feedViewer()
	q := dto.FeedCreate{ID: feedID, ImageURLs: []string{oldImage}, ImageDetails: map[string]media.ImageDetailsDTO{oldImage: {Event: &media.ImageEventReference{ID: "a"}, Location: "wrong"}}}
	if _, code := CreateFeedPost(t.Context(), nil, nil, q); code != 400 {
		t.Fatal(code)
	}
	if _, code := CreateFeedPost(t.Context(), nil, u, dto.FeedCreate{}); code != 400 {
		t.Fatal(code)
	}
	empty, fail, w := feedRows(), testdb.Failure(), testdb.Written(1)
	post := feedRows(bson.M{"_id": feedID, "creatorUserId": "editor", "imageUrls": bson.A{oldImage}})
	item := feedRows(bson.M{"category": "feed", "status": "accepted", "ownerUserId": "editor", "sourceId": feedID, "version": 1})
	for _, tc := range []struct {
		steps  []bson.D
		status int
	}{
		{[]bson.D{fail}, 503}, {[]bson.D{empty, fail}, 503}, {[]bson.D{empty, empty}, 400},
		{[]bson.D{feedRows(bson.M{"creatorUserId": "other"})}, 409},
		{[]bson.D{feedRows(bson.M{"creatorUserId": "editor", "imageUrls": bson.A{}})}, 503},
		{[]bson.D{feedRows(bson.M{"creatorUserId": "editor"})}, 503},
		{[]bson.D{empty, feedOptions(), testdb.DuplicateKey(), post, fail}, 503},
		{[]bson.D{post, empty, item, w, empty}, 200},
	} {
		if out, code := CreateFeedPost(t.Context(), testdb.Offline(t, tc.steps...).DB, u, q); code != tc.status {
			t.Fatal(out, tc, code)
		}
	}
	u["images"] = bson.A{"avatar"}
	db := testdb.Offline(t, empty, feedOptions(), w, empty, item, w, empty)
	out, code := CreateFeedPost(t.Context(), db.DB, u, q)
	if code != 200 || out["creatorAvatarUrl"] != "avatar" || out["moderationStatus"] != "accepted" || db.Commands[2].Lookup("documents", "0", "imageDetails", oldImage, "location").StringValue() != "Berlin" {
		t.Fatal(out, code, db.Commands)
	}
}

func TestRemoveFeedPost(t *testing.T) {
	fail := testdb.Failure()
	for _, tc := range []struct {
		reply bson.D
		code  int
	}{{fail, 503}, {feedRows(), 404}, {feedRows(bson.M{"creatorUserId": "other"}), 403}, {feedRows(bson.M{"creatorUserId": "editor"}), 503}} {
		if _, code := RemoveFeedPost(t.Context(), testdb.Offline(t, tc.reply, fail).DB, feedViewer(), feedID); code != tc.code {
			t.Fatal(tc, code)
		}
	}
}

func TestFirstFeedImage(t *testing.T) {
	for _, urls := range []any{[]string{}, bson.A{}, bson.A{42}, nil} {
		if firstFeedImage(urls) != "" {
			t.Fatal(urls)
		}
	}
	for _, urls := range []any{[]string{"one", "two"}, bson.A{"one", "two"}} {
		if firstFeedImage(urls) != "one" {
			t.Fatal(urls)
		}
	}
}
