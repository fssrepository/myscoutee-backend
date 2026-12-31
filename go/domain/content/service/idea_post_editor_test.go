package service

import (
	"strconv"
	"strings"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/content/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	images "github.com/fssrepository/myscoutee-base/server/go/domain/media/dto"
	storage "github.com/fssrepository/myscoutee-base/server/go/domain/media/service"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestDeleteOnlyEditorUploadsInCurrentStore(t *testing.T) {
	for group, demo := range map[string]bool{"private/images/editor/image/set": false, "images/editor/image/set": false, "public/demo/images/editor/image/set": true} {
		if !ownsArticleUpload(group, "editor", demo) || ownsArticleUpload(group, "edit", demo) || ownsArticleUpload(group, "editor", !demo) {
			t.Fatalf("incorrect deletion scope for %s", group)
		}
	}
	if ownsArticleUpload("public/branding/images/editor/image/set", "editor", false) {
		t.Fatal("branding asset treated as editor upload")
	}
}

func TestArticleImagesAndExcerpt(t *testing.T) {
	urls := []string{" ", oldImage}
	for i := range 25 {
		urls = append(urls, strconv.Itoa(i))
	}
	if got := ideaImages(oldImage, urls); len(got) != 24 || got[0] != oldImage || got[23] != "22" {
		t.Fatal(got)
	}
	if ownsArticleUpload("images//image/x", "", false) || ownsArticleUpload("images/a/image/", "a", false) || ownsArticleUpload("images/a/image/b/c", "a", false) {
		t.Fatal("invalid group")
	}
	prefix := strings.Repeat("x", 178)
	if got := ideaExcerpt(prefix + "😀!"); got != prefix+"…" {
		t.Fatal(got)
	}
	if got := ideaExcerpt(" a  b\n c "); got != "a b c" {
		t.Fatal(got)
	}
}

func TestSaveArticle(t *testing.T) {
	type save = dto.IdeaPostSave
	w, fail, empty := testdb.Written(1), testdb.Failure(), ideaRows()
	row := bson.M{"_id": "a", "createdDate": "then", "contentHtml": "<p>Text</p>", "imageUrl": oldImage}
	s := ideasFixture(t, w)
	got, code := s.Save(t.Context(), save{ContentHTML: "<p>Text</p><script>drop</script>", SubmittedAtISO: "2026-01-02T00:00:00Z"}, "editor", storage.Storage{})
	if code != 200 || got["contentHtml"] != "<p>Text</p>" || got["excerpt"] != "Text" || !strings.HasPrefix(got["contentKey"].(string), "idea-") || got["published"] != true {
		t.Fatal(got, code)
	}
	for _, tc := range []struct {
		name    string
		steps   []bson.D
		request save
		status  int
	}{
		{"lookup", []bson.D{fail}, save{ID: "a"}, 500},
		{"wrong group", []bson.D{ideaRows(bson.M{"workspaceGroupId": "g"})}, save{ID: "a"}, 403},
		{"insert", []bson.D{empty, fail}, save{ID: "a"}, 500},
		{"new language", []bson.D{empty, w}, save{ContentKey: "a", Excerpt: "manual", Published: new(false)}, 200},
		{"replace", []bson.D{ideaRows(row), fail}, save{ID: "a"}, 500},
		{"lost row", []bson.D{ideaRows(row), testdb.Written(0)}, save{ID: "a"}, 500},
		{"too deep", nil, save{ContentHTML: strings.Repeat("<div>", 520)}, 400},
		{"invalid details", []bson.D{ideaRows(bson.M{"_id": "a", "imageDetails": "bad"})}, save{ID: "a", ImageURL: "a"}, 500},
		{"invalid detail type", []bson.D{ideaRows(bson.M{"_id": "a", "imageDetails": bson.M{"foo": "bad"}})}, save{ID: "a", ImageURL: "foo"}, 500},
		{"long caption", nil, save{ImageURL: "a", ImageDetails: map[string]images.ImageDetailsDTO{"a": {Caption: strings.Repeat("a", 41)}}}, 400},
		{"invalid image key", nil, save{ImageURL: "a\x00b", ImageDetails: map[string]images.ImageDetailsDTO{"a\x00b": {Caption: "test"}}}, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, code := ideasFixture(t, tc.steps...).Save(t.Context(), tc.request, "editor", storage.Storage{}); code != tc.status {
				t.Fatal(code)
			}
		})
	}
	s = ideasFixture(t, ideaRows(bson.M{"_id": "a", "workspaceGroupId": "g", "imageDetails": bson.M{"pic": bson.M{"caption": "caption"}}}), w)
	s.Group = new("g")
	got, code = s.Save(t.Context(), save{ID: "a", ImageURL: "pic", Excerpt: "manual"}, "editor", storage.Storage{})
	if code != 200 || got["workspaceGroupId"] != "g" || got["imageDetails"].(bson.M)["pic"].(bson.M)["caption"] != "caption" {
		t.Fatal(got, code)
	}
}

func TestArticleMediaCleanup(t *testing.T) {
	const keep = "/media/public?key=images/editor/image/kept/original"
	const other = "/media/public?key=images/other/image/old/original"
	old := ideaRows(bson.M{"_id": "a", "imageUrl": oldImage, "imageUrls": bson.A{other, keep, "plain"}})
	q := dto.IdeaPostSave{ID: "a", ImageURL: keep, ImageURLs: []string{"plain"}, RemovedImageURLs: []string{oldImage}, Excerpt: "custom", ContentHTML: "<p>Body</p>"}
	for _, tc := range []struct {
		fail    string
		code, n int
	}{{"", 200, 4}, {oldGroup + "/original", 500, 1}} {
		store := &postStore{fail: tc.fail}
		got, code := ideasFixture(t, old, testdb.Written(1)).Save(t.Context(), q, "editor", storage.Storage{Store: store})
		if code != tc.code || len(store.deleted) != tc.n || code == 200 && got["excerpt"] != "custom" {
			t.Fatal(got, code, store.deleted)
		}
		for _, key := range store.deleted {
			if !strings.HasPrefix(key, oldGroup+"/") {
				t.Fatal(store.deleted)
			}
		}
	}
}

func TestTrashArticle(t *testing.T) {
	if _, code := (IdeaPosts{}).Trash(t.Context(), " ", "u", true); code != 400 {
		t.Fatal(code)
	}
	result := func(value any) bson.D { return bson.D{{Key: "ok", Value: 1}, {Key: "value", Value: value}} }
	for _, tc := range []struct {
		steps  []bson.D
		status int
	}{
		{[]bson.D{testdb.Failure()}, 500}, {[]bson.D{result(nil), ideaRows()}, 404}, {[]bson.D{result(nil), testdb.Failure()}, 500}, {[]bson.D{result(nil), ideaRows(bson.M{"_id": "a"})}, 403},
		{[]bson.D{result(bson.M{"_id": "a", "trashed": true})}, 200},
	} {
		for _, trash := range []bool{false, true} {
			if _, code := ideasFixture(t, tc.steps...).Trash(t.Context(), "a", "u", trash); code != tc.status {
				t.Fatal(tc, code)
			}
		}
	}
}
