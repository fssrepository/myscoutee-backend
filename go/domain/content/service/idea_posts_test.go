package service

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	help "github.com/fssrepository/myscoutee-base/server/go/domain/help/controller"
	localization "github.com/fssrepository/myscoutee-base/server/go/domain/localization/service"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func ideasFixture(t *testing.T, steps ...bson.D) IdeaPosts {
	return IdeaPosts{DB: testdb.Offline(t, steps...).DB, Languages: help.Config{Languages: map[string]string{"en": "English", "hu": "Hungarian", "de": "German"}, Groups: []string{"myscoutee-work"}}}
}
func ideaRows(rows ...bson.M) bson.D { return testdb.Rows("ideaPosts", rows...) }

func TestPublicArticleCursor(t *testing.T) {
	fail, empty := testdb.Failure(), ideaRows()
	if _, code := ideasFixture(t, fail).Article(t.Context(), "en", "a"); code != 500 {
		t.Fatal(code)
	}
	enc := func(raw string) string { return base64.URLEncoding.EncodeToString([]byte(raw)) }
	for _, raw := range []string{"!", enc("bad"), enc("xx\ndate\nx"), enc("de\ndate\nx"), enc("hu\n\nx"), enc("hu\ndate\n")} {
		if _, code := ideasFixture(t).Public(t.Context(), "hu", raw, 0, 1, false); code != 400 {
			t.Fatal(raw, code)
		}
	}
	total := ideaRows(bson.M{"n": int64(2)})
	articles := ideaRows(bson.M{"_id": "a", "submittedAtIso": "date"}, bson.M{"_id": "b"})
	got, code := ideasFixture(t, empty, total, articles).Public(t.Context(), "hu", "", 0, 1, false)
	next := base64.RawURLEncoding.EncodeToString([]byte("en\ndate\na"))
	if code != 200 || got["nextCursor"] != next || len(got["records"].([]bson.M)) != 1 {
		t.Fatal(got, code)
	}
	for _, tc := range []struct {
		lang, raw string
		preview   bool
		steps     []bson.D
		status    int
	}{
		{"hu", next, false, []bson.D{empty}, 200}, {"en", "", false, []bson.D{empty}, 200}, {"hu", enc("hu\ndate\nx"), false, []bson.D{empty}, 200},
		{"hu", "", true, []bson.D{total, articles}, 200}, {"hu", "", false, []bson.D{fail}, 500},
	} {
		got, code := ideasFixture(t, tc.steps...).Public(t.Context(), tc.lang, tc.raw, 0, 1, tc.preview)
		if code != tc.status || got["nextCursor"] != nil {
			t.Fatal(tc, got, code)
		}
	}
}

func TestAdminArticleCursor(t *testing.T) {
	for k, v := range map[string]string{"draft": "drafts", "trash": "trashed", "published": "published", "featured": "featured", "other": "all"} {
		if ideaStatus(k) != v {
			t.Fatal(k)
		}
	}
	size := new(int32(1))
	for _, raw := range []string{"{", "{}", `{"lang":"en","status":"draft"}`, `{"lang":"en"}`, `{"lang":"en","id":"a"}`} {
		if _, code := ideasFixture(t).Admin(t.Context(), "en", "all", raw, size); code != 400 {
			t.Fatal(raw, code)
		}
	}
	articles := ideaRows(bson.M{"_id": "a", "submittedAtIso": "date"}, bson.M{"_id": "b"})
	if out, code := ideasFixture(t, articles).Admin(t.Context(), "en", "all", "", nil); code != 200 || len(out.([]bson.M)) != 2 {
		t.Fatal(out, code)
	}
	if _, code := ideasFixture(t, testdb.Failure()).Admin(t.Context(), "en", "all", "", size); code != 500 {
		t.Fatal(code)
	}
	s := ideasFixture(t, ideaRows(bson.M{"_id": bson.M{}, "n": 2}), articles, ideaRows())
	out, code := s.Admin(t.Context(), "en", "all", "", size)
	if code != 200 || out.(bson.M)["total"] != int64(2) {
		t.Fatal(out, code)
	}
	raw := out.(bson.M)["nextCursor"].(string)
	if got, code := s.Admin(t.Context(), "en", "all", raw, size); code != 200 || got.(bson.M)["nextCursor"] != nil {
		t.Fatal(got, code)
	}
}

func TestLandingPages(t *testing.T) {
	for _, ref := range []string{"/media/public?key=a", "/api/media/public?key=b", "/assets/icon", "https://example.test"} {
		if articleImage(ref) != ref {
			t.Fatal(ref)
		}
	}
	for _, tc := range [][3]string{{"xx", "dating", ""}, {"es", "work", ""}, {"hu", "other", ""}, {"hu", "community", ""}, {"en", "work", "a/b"}, {"en", "work", "."}, {"en", "work", ".."}} {
		if _, code := ideasFixture(t).Page(t.Context(), nil, tc[0], tc[1], tc[2]); code != 404 {
			t.Fatal(tc, code)
		}
	}
	labels := localization.Consumer(nil)
	fail := testdb.Failure()
	for _, tc := range []struct {
		key    string
		reply  bson.D
		status int
	}{
		{"", fail, 500}, {"a", fail, 500}, {"a", ideaRows(), 404}, {"a", ideaRows(bson.M{"lang": "hu", "contentHtml": "<script>x</script>"}), 404},
		{"a", ideaRows(bson.M{"lang": "hu", "contentHtml": strings.Repeat("<div>", 520)}), 500},
	} {
		if _, code := ideasFixture(t, tc.reply).Page(t.Context(), labels, "hu", "work", tc.key); code != tc.status {
			t.Fatal(tc, code)
		}
	}
	links := ideaRows(bson.M{}, bson.M{"contentKey": "a", "title": "A"})
	page, code := ideasFixture(t, links).Page(t.Context(), labels, "hu", "dating", "")
	if code != 200 || len(page.Articles) != 1 || page.Articles[0].Path != "/hu/dating/articles/a" || len(page.Translations) != 3 {
		t.Fatal(page, code)
	}
	article := ideaRows(bson.M{"lang": "en"}, bson.M{"lang": "hu", "contentHtml": "<b>Hi</b>"})
	page, code = ideasFixture(t, article).Page(t.Context(), labels, "hu", "work", "a")
	if code != 200 || page.Body != "<b>Hi</b>" || page.Translations["en"] != "/en/work/articles/a" {
		t.Fatal(page, code)
	}
	broken := localization.Consumer(func(context.Context, string, string, string) (localization.Bundle, error) {
		return localization.Bundle{}, errors.New("offline")
	})
	if _, code := ideasFixture(t, links).Page(t.Context(), broken, "hu", "dating", ""); code != 500 {
		t.Fatal(code)
	}
}
