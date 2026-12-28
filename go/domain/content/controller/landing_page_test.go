package controller

import (
	"encoding/json"
	"encoding/xml"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/content/service"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	help "github.com/fssrepository/myscoutee-base/server/go/domain/help/controller"
	localization "github.com/fssrepository/myscoutee-base/server/go/domain/localization/service"
	"go.mongodb.org/mongo-driver/v2/bson"
	groups "github.com/fssrepository/myscoutee-backend/go/domain/groups/api"
)

func TestLandingArticlePage(t *testing.T) {
	article := bson.M{"lang": "hu", "title": "A <title>", "contentHtml": `<p>Szia</p><!--#include virtual="/private" --><img src="/media/public?key=a" onerror="boom"><script>boom</script>`, "imageUrl": "/media/public?key=a", "submittedAtIso": "2026-01-01T00:00:00Z"}
	other := bson.M{"lang": "en", "contentHtml": "<p>Not Hungarian</p>"}
	db := testdb.Offline(t, testdb.Rows("ideaPosts", article, other), testdb.Rows("ideaPosts", other))
	ideas := service.IdeaPosts{DB: db.DB, Languages: help.Config{Languages: map[string]string{"hu": "Magyar", "en": "English"}, Groups: []string{"myscoutee-work"}}}
	p, code := ideas.Page(t.Context(), localization.Consumer(nil), "hu", "work", "key")
	if code != 200 || len(p.Translations) != 2 || p.Translations["en"] != "/en/work/articles/key" {
		t.Fatal(p, code)
	}
	f := db.Commands[0].Lookup("filter").Document()
	if f.Lookup("workspaceGroupId").StringValue() != "myscoutee-work" || !f.Lookup("published").Boolean() || !f.Lookup("trashed", "$ne").Boolean() {
		t.Fatal(f)
	}
	out, err := renderLanding(`<html lang="en"><title>MyScoutee</title><meta name="viewport"><app-root>Spinner</app-root><script src="main-hash.js"></script></html>`, p)
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{`lang="hu"`, "Szia", "A &lt;title&gt;", "main-hash.js", "/media/public?key=a"} {
		if !strings.Contains(out, expected) {
			t.Fatal(out)
		}
	}
	for _, bad := range []string{"<script>boom", "<!--#", "onerror", "Not Hungarian", "Spinner"} {
		if strings.Contains(out, bad) {
			t.Fatal(out)
		}
	}
	for _, path := range [][3]string{{"hu", "work", "key"}, {"fr", "work", "key"}, {"hu", "other", "key"}, {"en", "work", "../"}} {
		if _, code := ideas.Page(t.Context(), nil, path[0], path[1], path[2]); code != 404 {
			t.Fatal(path, code)
		}
	}
	if len(db.Commands) != 2 {
		t.Fatal(db.Commands)
	}
}

func TestLandingMetadata(t *testing.T) {
	t.Setenv("MYSCOUTEE_PUBLIC_API_BASE_URL", "https://example.test/api")
	p := &service.LandingPage{LandingLink: service.LandingLink{Path: "/en/work/articles/a", Title: "Test </script>", Description: "Hello & bye", Image: "/api/media/public?key=a"}, Lang: "en", Body: "<p>Text</p>", Translations: map[string]string{"hu": "/hu/work/articles/a", "en": "/en/work/articles/a"}}
	shell := `<title>Old</title><link rel="canonical" href="/"><meta name="viewport">`
	head, err := pageHead(shell, p)
	if err != nil || strings.Count(head, `rel="canonical"`) != 1 || strings.Count(head, `hreflang="`) != 2 || strings.Count(head, "</script>") != 1 || !strings.Contains(head, `content="https://example.test/api/media/public?key=a"`) {
		t.Fatal(head, err)
	}
	_, tail, _ := strings.Cut(head, `type="application/ld+json">`)
	data, _, _ := strings.Cut(tail, "</script>")
	var ld map[string]string
	if json.Unmarshal([]byte(data), &ld) != nil || ld["headline"] != p.Title || ld["@type"] != "Article" || ld["mainEntityOfPage"] != "https://example.test/en/work/articles/a" {
		t.Fatal(data)
	}
	p.Body = ""
	head, err = pageHead(shell, p)
	if err != nil || strings.Contains(head, "ld+json") {
		t.Fatal(head, err)
	}
}

func TestSitemapPublishedChanges(t *testing.T) {
	t.Setenv("MYSCOUTEE_PUBLIC_API_BASE_URL", "https://example.test/api")
	db := testdb.Offline(t, testdb.Rows("ideaPosts", bson.M{"lang": "en", "contentKey": "one", "workspaceGroupId": "myscoutee-work"}), testdb.Rows("ideaPosts"))
	l := Landing{Documents: help.Config{Languages: map[string]string{"en": "English"}, Groups: []string{"myscoutee-work"}}}
	for i, n := range []int{3, 2} {
		w := httptest.NewRecorder()
		l.sitemap(db.DB)(w, httptest.NewRequest("GET", "/landing/sitemap.xml", nil))
		var result sitemap
		if xml.Unmarshal(w.Body.Bytes(), &result) != nil || len(result.Locations) != n || strings.Contains(w.Body.String(), "/work/articles/one") != (i == 0) {
			t.Fatal(w.Body.String())
		}
		f := db.Commands[i].Lookup("filter").Document()
		if !f.Lookup("published").Boolean() || !f.Lookup("trashed", "$ne").Boolean() {
			t.Fatal(f)
		}
	}
}

func TestWorkspaceAvailabilityOnPublicPages(t *testing.T) {
	db := testdb.Offline(t, testdb.Rows("deploymentConfigurations", bson.M{"enabledWorkspaceTypes": bson.A{"work"}}),
		testdb.Rows("ideaPosts", bson.M{"lang": "en", "contentKey": "hidden"}, bson.M{"lang": "en", "workspaceGroupId": "myscoutee-work", "contentKey": "open"}))
	if err := groups.WatchWorkspaceTypes(t.Context(), db.DB, nil); err != nil {
		t.Fatal(err)
	}
	l := Landing{Documents: help.Config{Languages: map[string]string{"en": "English"}, Groups: []string{"myscoutee-work"}}}
	ideas := service.IdeaPosts{DB: db.DB, Languages: l.Documents}
	for _, key := range []string{"", "hidden"} {
		if _, status := ideas.Page(t.Context(), nil, "en", "dating", key); status != 404 {
			t.Fatal(status)
		}
	}
	w := httptest.NewRecorder()
	l.sitemap(db.DB)(w, httptest.NewRequest("GET", "/landing/sitemap.xml", nil))
	if strings.Contains(w.Body.String(), "/dating") || !strings.Contains(w.Body.String(), "/work/articles/open") {
		t.Fatal(w.Body.String())
	}
}
