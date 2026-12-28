package controller

import (
	"encoding/xml"
	"net/http"
	"slices"
	"sort"
	"strings"

	"github.com/fssrepository/myscoutee-backend/go/domain/content/repository"
	"github.com/fssrepository/myscoutee-backend/go/domain/content/service"
	groups "github.com/fssrepository/myscoutee-backend/go/domain/groups/api"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

type sitemapURL struct {
	Loc string `xml:"loc"`
}
type sitemap struct {
	XMLName   xml.Name     `xml:"http://www.sitemaps.org/schemas/sitemap/0.9 urlset"`
	Locations []sitemapURL `xml:"url"`
}

func (l Landing) sitemap(db *mongo.Database) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		origin := publicOrigin()
		var pages []string
		modes := map[string]string{}
		var languages, ids []string
		for _, lang := range service.LandingLanguages {
			if l.Documents.SupportedLanguage(lang) != "" {
				languages = append(languages, lang)
			}
		}
		for _, mode := range groups.EnabledTypes(db) {
			id := groups.BaseID(mode)
			if id != "" {
				if !slices.Contains(l.Documents.Groups, id) {
					continue
				}
				ids = append(ids, id)
			}
			modes[id] = mode
			for _, lang := range languages {
				pages = append(pages, origin+service.PagePath(lang, mode, ""))
			}
		}
		rows, err := repository.SitemapArticles(r.Context(), db, ids, languages)
		if err != nil {
			w.WriteHeader(500)
			return
		}
		for _, row := range rows {
			key, _ := row["contentKey"].(string)
			id, _ := row["workspaceGroupId"].(string)
			lang, _ := row["lang"].(string)
			if key == "" || key == "." || key == ".." || strings.ContainsAny(key, "/\\") || modes[id] == "" || !slices.Contains(languages, lang) {
				continue
			}
			pages = append(pages, origin+service.PagePath(lang, modes[id], key))
		}
		sort.Strings(pages)
		w.Header().Set("Content-Type", "application/xml; charset=utf-8")
		w.Write([]byte(xml.Header))
		result := sitemap{}
		for _, loc := range pages {
			result.Locations = append(result.Locations, sitemapURL{Loc: loc})
		}
		xml.NewEncoder(w).Encode(result)
	}
}
