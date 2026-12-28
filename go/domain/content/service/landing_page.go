package service

import (
	"context"
	"html/template"
	"net/url"
	"slices"
	"strings"

	"github.com/fssrepository/myscoutee-backend/go/domain/content/mapper"
	"github.com/fssrepository/myscoutee-backend/go/domain/content/repository"
	groups "github.com/fssrepository/myscoutee-backend/go/domain/groups/api"
	localization "github.com/fssrepository/myscoutee-base/server/go/domain/localization/service"
	"go.mongodb.org/mongo-driver/v2/bson"
)

var LandingLanguages = []string{"en", "hu", "de", "es"}

type LandingLink struct {
	Path, Title, Description, Image string
}

type LandingPage struct {
	LandingLink
	Lang, Home, Heading, Intro, Privacy, Terms string
	Articles                                   []LandingLink
	Translations                               map[string]string
	Body                                       template.HTML
	Published                                  string
}

func articleImage(src string) string {
	if strings.HasPrefix(src, "/media/public?") || strings.HasPrefix(src, "/api/media/public?") || strings.HasPrefix(src, "/assets/") || strings.HasPrefix(src, "https://") {
		return src
	}
	return ""
}

func articleLink(row bson.M, path string) LandingLink {
	title, _ := row["title"].(string)
	desc, _ := row["excerpt"].(string)
	cover, _ := row["imageUrl"].(string)
	return LandingLink{Path: path, Title: title, Description: desc, Image: articleImage(cover)}
}

func PagePath(lang, mode, key string) string {
	path := "/" + lang + "/" + mode
	if key != "" {
		path += "/articles/" + url.PathEscape(key)
	}
	return path
}

func (s IdeaPosts) Page(ctx context.Context, labels *localization.Cache, lang, mode, key string) (*LandingPage, int) {
	if !slices.Contains(LandingLanguages, lang) || s.Languages.SupportedLanguage(lang) == "" || !slices.Contains(groups.EnabledTypes(s.DB), mode) || strings.ContainsAny(key, "/\\") || key == "." || key == ".." {
		return nil, 404
	}
	prefix := "landing"
	if id := groups.BaseID(mode); id != "" {
		if !slices.Contains(s.Languages.Groups, id) {
			return nil, 404
		}
		s.Group = &id
		prefix += "." + mode
	}
	p := &LandingPage{Lang: lang, Home: PagePath(lang, mode, ""), Translations: map[string]string{}}
	if key != "" {
		rows, err := repository.ArticleTranslations(ctx, s.DB, s.Group, key, LandingLanguages)
		if err != nil {
			return nil, 500
		}
		for _, row := range rows {
			language, _ := row["lang"].(string)
			path := PagePath(language, mode, key)
			p.Translations[language] = path
			if language != lang {
				continue
			}
			raw, _ := row["contentHtml"].(string)
			clean, _, err := cleanIdeaHTML(raw, nil)
			if err != nil {
				return nil, 500
			}
			if clean == "" {
				return nil, 404
			}
			p.Body = template.HTML(clean)
			p.LandingLink = articleLink(row, path)
			p.Published, _ = row["submittedAtIso"].(string)
		}
		if p.Body == "" {
			return nil, 404
		}
	} else {
		rows, err := repository.LandingLinks(ctx, s.DB, s.Group, lang)
		if err != nil {
			return nil, 500
		}
		for _, row := range rows {
			post := mapper.IdeaPost(row, s.Languages)
			k, _ := post["contentKey"].(string)
			if k != "" {
				p.Articles = append(p.Articles, articleLink(row, PagePath(lang, mode, k)))
			}
		}
		for _, language := range LandingLanguages {
			if s.Languages.SupportedLanguage(language) != "" {
				p.Translations[language] = PagePath(language, mode, "")
			}
		}
	}
	catalog, err := labels.Resolve(ctx, lang)
	if err != nil {
		return nil, 500
	}
	p.Privacy, _ = catalog.Message(lang, "privacy.data")
	p.Terms, _ = catalog.Message(lang, "terms")
	if key == "" {
		p.Path = p.Home
		p.Heading, _ = catalog.Message(lang, prefix+".hero.history")
		p.Intro, _ = catalog.Message(lang, prefix+".hero.return")
		p.Title = p.Heading
		p.Description, _ = catalog.Message(lang, prefix+".footer.description")
	}
	return p, 200
}
