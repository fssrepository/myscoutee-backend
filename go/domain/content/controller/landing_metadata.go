package controller

import (
	"bytes"
	"errors"
	"html/template"
	"net/url"
	"os"
	"strings"

	"github.com/fssrepository/myscoutee-backend/go/domain/content/service"
)

func publicOrigin() string {
	u, err := url.Parse(os.Getenv("MYSCOUTEE_PUBLIC_API_BASE_URL"))
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return "https://myscoutee.com"
	}
	return u.Scheme + "://" + u.Host
}

var landingMetadata = template.Must(template.New("metadata").Parse(`<title>{{.Title}} | MyScoutee</title>
<meta name="description" content="{{.Description}}">
<link rel="canonical" data-page="{{.Path}}" href="{{.Origin}}{{.Path}}">
{{range $lang,$path:=.Translations}}<link data-page rel="alternate" hreflang="{{$lang}}" href="{{$.Origin}}{{$path}}">
{{end}}<meta property="og:type" content="{{if .Article}}article{{else}}website{{end}}">
<meta property="og:site_name" content="MyScoutee">
<meta property="og:title" content="{{.Title}} | MyScoutee">
<meta property="og:description" content="{{.Description}}">
<meta property="og:url" content="{{.Origin}}{{.Path}}">
<meta property="og:image" content="{{.Cover}}">
<meta property="og:image:alt" content="{{.Title}}">
{{if .Article}}<script data-page type="application/ld+json">{{.Article}}</script>{{end}}
`))

func pageHead(before string, p *service.LandingPage) (string, error) {
	start, rest, found := strings.Cut(before, "<title>")
	_, end, ok := strings.Cut(rest, `<meta name="viewport"`)
	if !found || !ok {
		return "", errors.New("missing Angular head boundaries")
	}
	origin := publicOrigin()
	cover := p.Image
	if cover == "" {
		cover = "/assets/icon/android-chrome-512x512.png"
	}
	if strings.HasPrefix(cover, "/") {
		cover = origin + cover
	}
	var article map[string]string
	if p.Body != "" {
		article = map[string]string{"@context": "https://schema.org", "@type": "Article", "headline": p.Title, "description": p.Description, "inLanguage": p.Lang, "mainEntityOfPage": origin + p.Path, "image": cover, "datePublished": p.Published}
	}
	var head bytes.Buffer
	err := landingMetadata.Execute(&head, struct {
		*service.LandingPage
		Origin, Cover string
		Article       map[string]string
	}{p, origin, cover, article})
	return start + head.String() + `<meta name="viewport"` + end, err
}
