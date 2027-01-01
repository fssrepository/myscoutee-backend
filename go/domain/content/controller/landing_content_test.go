package controller

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/content/service"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"github.com/fssrepository/myscoutee-backend/go/internal/testhttp"
	"github.com/fssrepository/myscoutee-base/server/go/common/bootstrap"
	help "github.com/fssrepository/myscoutee-base/server/go/domain/help/controller"
	localization "github.com/fssrepository/myscoutee-base/server/go/domain/localization/service"
	"github.com/fssrepository/myscoutee-base/server/go/domain/platform/api"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func landingRequest(t *testing.T, path string, transport http.RoundTripper, steps ...bson.D) *httptest.ResponseRecorder {
	t.Helper()
	db := testdb.Offline(t, steps...).DB
	l := Landing{shellTransport: transport, Documents: help.Config{Languages: map[string]string{"en": "English"}, Groups: []string{"myscoutee-work"}}, Labels: map[*mongo.Database]*localization.Cache{db: localization.Consumer(nil)}}
	mux := http.NewServeMux()
	if err := l.Register(t.Context(), mux, bootstrap.Databases{Real: db, Demo: db}); err != nil {
		t.Fatal(err)
	}
	out := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/landing/"+path, nil)
	r.Header.Set("Authorization", "private")
	mux.ServeHTTP(out, r)
	return out
}

func TestLandingGroupID(t *testing.T) {
	entry := api.LandingEntry{Default: "work", Available: []string{"dating", "work"}}
	for _, tc := range []struct {
		id       string
		explicit bool
		want     string
	}{
		{"", false, "myscoutee-work"},
		{"", true, ""},
		{"myscoutee-work", true, "myscoutee-work"},
		{"myscoutee-community", true, "myscoutee-work"},
	} {
		if got := landingGroupID(entry, tc.id, tc.explicit); got != tc.want {
			t.Errorf("landingGroupID(%q, %t) = %q, want %q", tc.id, tc.explicit, got, tc.want)
		}
	}
}

func TestLandingContent(t *testing.T) {
	t.Setenv("AUTH_REGION_SECURITY_ENABLED", "true")
	empty, fail := contentRows(), testdb.Failure()
	for _, tc := range []struct {
		path     string
		steps    []bson.D
		status   int
		contains string
	}{
		{"robots.txt", nil, 200, "Sitemap:"}, {"articles?groupId=other", nil, 404, ""}, {"articles?groupId=myscoutee-community", nil, 404, ""},
		{"articles?contentKey=a", []bson.D{empty}, 404, ""}, {"articles?contentKey=a", []bson.D{contentRows(bson.M{"title": "Test"})}, 200, "Test"},
		{"articles?page=x", nil, 400, ""}, {"articles?pageSize=x", nil, 400, ""}, {"articles?cursor=!", nil, 400, ""}, {"articles", []bson.D{empty}, 200, "records"},
		{"content?latitude=bad", nil, 400, ""}, {"content?latitude=1&longitude=2", []bson.D{fail}, 500, ""},
		{"content?latitude=NaN&longitude=Inf&groupId=myscoutee-work", []bson.D{empty, empty, empty, empty, empty}, 200, "myscoutee-work"},
		{"sitemap.xml", []bson.D{fail}, 500, ""}, {"pages/xx/dating", nil, 404, ""},
	} {
		out := landingRequest(t, tc.path, nil, tc.steps...)
		if out.Code != tc.status || !strings.Contains(out.Body.String(), tc.contains) {
			t.Fatal(tc.path, out.Code, out.Body.String())
		}
	}
	steps := slices.Repeat([]bson.D{empty}, 5)
	for i := range steps {
		trial := append(slices.Clone(steps[:i]), fail)
		if out := landingRequest(t, "content", nil, trial...); out.Code != 500 {
			t.Fatal(i, out.Code)
		}
	}
	t.Setenv("AUTH_REGION_SECURITY_ENABLED", "false")
	if out := landingRequest(t, "content?latitude=1&longitude=2", nil, steps...); out.Code != 200 || !strings.Contains(out.Body.String(), "loginAvailability") {
		t.Fatal(out.Code, out.Body.String())
	}
	var invalid []bson.M
	for _, key := range []string{"", ".", "..", "a/b"} {
		invalid = append(invalid, bson.M{"contentKey": key, "lang": "en"})
	}
	invalid = append(invalid, bson.M{"contentKey": "wrong", "lang": "zz"})
	if out := landingRequest(t, "sitemap.xml", nil, contentRows(invalid...)); out.Code != 200 || strings.Contains(out.Body.String(), "/articles/") {
		t.Fatal(out.Body.String())
	}
}

func TestLandingShell(t *testing.T) {
	const shell = `<html lang="en"><title>MyScoutee</title><meta name="viewport"><app-root></app-root></html>`
	for _, bad := range []string{"", "<app-root>", "<app-root></app-root>", "<app-root></app-root></html>", "<title><app-root></app-root></html>"} {
		if _, err := renderLanding(bad, &service.LandingPage{}); err == nil {
			t.Fatal(bad)
		}
	}
	if _, err := renderLanding(shell, nil); err == nil {
		t.Fatal("missing body model")
	}
	for _, tc := range []struct{ url, want string }{{"%", "https://myscoutee.com"}, {"", "https://myscoutee.com"}, {"ftp://invalid", "https://myscoutee.com"}, {"http://localhost/api", "http://localhost"}} {
		t.Setenv("MYSCOUTEE_PUBLIC_API_BASE_URL", tc.url)
		if publicOrigin() != tc.want {
			t.Fatal(tc)
		}
	}
	p := &service.LandingPage{}
	p.Image = "https://example.test/cover"
	if head, err := pageHead(`<title><meta name="viewport"`, p); err != nil || !strings.Contains(head, p.Image) {
		t.Fatal(head, err)
	}
	t.Setenv("MYSCOUTEE_LANDING_SHELL_URL", "%")
	if _, err := (Landing{}).landingShell(t.Context()); err == nil {
		t.Fatal("invalid url")
	}
	t.Setenv("MYSCOUTEE_LANDING_SHELL_URL", "http://shell.test/")
	for _, tc := range []struct {
		status int
		body   string
		want   int
	}{{302, "", 503}, {404, "", 503}, {200, "bad", 503}, {200, shell, 200}} {
		calls := 0
		transport := testhttp.Handler(func(w http.ResponseWriter, r *http.Request) {
			calls++
			if r.Host != "landing-shell" || r.Header.Get("Authorization") != "" {
				t.Fatal(r.Host, r.Header)
			}
			w.Header().Set("Location", "/other")
			w.WriteHeader(tc.status)
			io.WriteString(w, tc.body)
		})
		out := landingRequest(t, "pages/en/dating", transport, contentRows())
		if out.Code != tc.want || calls != 1 || tc.want == 200 && out.Header().Get("Content-Language") != "en" {
			t.Fatal(tc, out.Code, calls)
		}
	}
	l := Landing{shellTransport: testhttp.Handler(func(http.ResponseWriter, *http.Request) { t.Fatal("canceled") })}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := l.landingShell(ctx); err == nil {
		t.Fatal("expected cancellation")
	}
}
