package controller

import (
	"bytes"
	"context"
	"html/template"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/domain/content/service"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

// Read the deployed index, including its hashed scripts, from the private
// nginx listener. Never forward a browser's host, cookies or credentials.
func (l Landing) landingShell(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, os.Getenv("MYSCOUTEE_LANDING_SHELL_URL"), nil)
	if err != nil {
		return "", err
	}
	req.Host = "landing-shell"
	client := http.Client{Transport: l.shellTransport, Timeout: 2 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return "", http.ErrMissingFile
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	return string(data), err
}

var landingBody = template.Must(template.New("body").Parse(`
<main style="max-width:48rem;margin:auto;padding:1rem;font:1rem/1.6 system-ui;color:#1c3356;overflow-wrap:anywhere">
<a href="{{.Home}}">MyScoutee</a>
{{if .Body}}<article><h1>{{.Title}}</h1>
{{.Body}}</article>
{{else}}<h1>{{.Heading}}</h1><p>{{.Intro}}</p><p>{{.Description}}</p>
{{range .Articles}}<article><h2><a href="{{.Path}}">{{.Title}}</a></h2>
{{if .Image}}<img width="320" loading="lazy" style="max-width:100%;height:auto" src="{{.Image}}" alt="">{{end}}
<p>{{.Description}}</p></article>{{end}}{{end}}
<footer><a href="/privacy-policy">{{.Privacy}}</a> · <a href="/terms">{{.Terms}}</a></footer>
</main>`))

func renderLanding(shell string, p *service.LandingPage) (string, error) {
	before, rest, found := strings.Cut(shell, "<app-root>")
	_, after, end := strings.Cut(rest, "</app-root>")
	if !found || !end || !strings.Contains(after, "</html>") {
		return "", http.ErrMissingFile
	}
	var body bytes.Buffer
	if err := landingBody.Execute(&body, p); err != nil {
		return "", err
	}
	before, err := pageHead(before, p)
	if err != nil {
		return "", err
	}
	before = strings.Replace(before, `<html lang="en"`, `<html lang="`+p.Lang+`"`, 1)
	return before + "<app-root>" + body.String() + "</app-root>" + after, nil
}

func (l Landing) page(db *mongo.Database) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ideas := service.IdeaPosts{DB: db, Languages: l.Documents}
		p, code := ideas.Page(r.Context(), l.Labels[db], r.PathValue("lang"), r.PathValue("mode"), r.PathValue("key"))
		if code != 200 {
			http.Error(w, http.StatusText(code), code)
			return
		}
		shell, err := l.landingShell(r.Context())
		if err != nil {
			w.WriteHeader(503)
			return
		}
		page, err := renderLanding(shell, p)
		if err != nil {
			w.WriteHeader(503)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Language", p.Lang)
		io.WriteString(w, page)
	}
}
