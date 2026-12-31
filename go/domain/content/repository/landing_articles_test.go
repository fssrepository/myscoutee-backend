package repository

import (
	"reflect"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestLandingArticlePages(t *testing.T) {
	ctx := t.Context()
	count := testdb.Rows(Ideas, bson.M{"n": 5})
	row := testdb.Rows(Ideas, bson.M{"_id": "a"})
	db := testdb.Offline(t, testdb.Failure(), testdb.Rows(Ideas), count, count, row, count, row, count, row)
	if _, _, err := LandingArticles(ctx, db.DB, "en", nil, false, nil, 0, 2); err == nil {
		t.Fatal("missing count failure")
	}
	for _, page := range []int32{0, 3} {
		rows, n, err := LandingArticles(ctx, db.DB, "en", nil, false, nil, page, 2)
		if err != nil || rows != nil || n != int64(page/3)*5 {
			t.Fatal(rows, n, err)
		}
	}
	cursor := &ArticleCursor{ID: "last", Submitted: "date"}
	for _, tc := range []struct {
		preview bool
		cursor  *ArticleCursor
		page    int32
		limit   int64
	}{{true, nil, 9, 8}, {false, nil, 1, 3}, {false, cursor, 9, 3}} {
		rows, n, err := LandingArticles(ctx, db.DB, "en", nil, tc.preview, tc.cursor, tc.page, 2)
		if err != nil || len(rows) != 1 || n != 5 {
			t.Fatal(rows, n, err)
		}
		cmd := db.Commands[len(db.Commands)-1]
		if cmd.Lookup("limit").AsInt64() != tc.limit || cmd.Lookup("sort", "_id").AsInt64() != -1 {
			t.Fatal(cmd)
		}
		switch {
		case tc.preview:
			if !cmd.Lookup("filter", "featured").Boolean() || !cmd.Lookup("skip").IsZero() {
				t.Fatal(cmd)
			}
		case tc.cursor != nil:
			if cmd.Lookup("filter", "$or", "1", "_id", "$lt").StringValue() != "last" || !cmd.Lookup("skip").IsZero() {
				t.Fatal(cmd)
			}
		default:
			if cmd.Lookup("skip").AsInt64() != 2 {
				t.Fatal(cmd)
			}
		}
	}
}

func TestAdminArticleTabs(t *testing.T) {
	ctx := t.Context()
	counts := testdb.Rows(Ideas, bson.M{"_id": bson.M{"trashed": true}, "n": 2}, bson.M{"_id": bson.M{"featured": true}, "n": 3}, bson.M{"_id": bson.M{"published": false}, "n": 1})
	expected := map[string]int64{"all": 4, "featured": 3, "published": 3, "drafts": 1, "trashed": 2}
	for _, status := range []string{"all", "featured", "published", "drafts", "trashed"} {
		db := testdb.Offline(t, counts, testdb.Rows(Ideas, bson.M{"_id": "a"}))
		rows, n, err := AdminArticles(ctx, db.DB, "de", status, nil, nil, 2)
		if err != nil || len(rows) != 1 || !reflect.DeepEqual(n, expected) {
			t.Fatal(rows, n, err)
		}
		filter := db.Commands[1].Lookup("filter").Document()
		if status != "trashed" && !filter.Lookup("trashed", "$ne").Boolean() {
			t.Fatal(filter)
		}
		switch status {
		case "published":
			if filter.Lookup("published", "$ne").Boolean() {
				t.Fatal(filter)
			}
		case "drafts":
			if filter.Lookup("published").Boolean() {
				t.Fatal(filter)
			}
		case "featured", "trashed":
			if !filter.Lookup(status).Boolean() {
				t.Fatal(filter)
			}
		}
	}
	db := testdb.Offline(t, testdb.Failure(), testdb.Rows(Ideas, bson.M{"n": "bad"}), testdb.Rows(Ideas), testdb.Rows(Ideas))
	for range 2 {
		if _, _, err := AdminArticles(ctx, db.DB, "en", "all", nil, nil, 2); err == nil {
			t.Fatal("missing counts error")
		}
	}
	if rows, n, err := AdminArticles(ctx, db.DB, "en", "all", nil, nil, 2); err != nil || rows != nil || n["all"] != 0 {
		t.Fatal(rows, n, err)
	}
	if _, n, err := AdminArticles(ctx, db.DB, "en", "all", nil, nil, 0); err != nil || n != nil || !db.Commands[3].Lookup("limit").IsZero() {
		t.Fatal(n, err)
	}
}

func TestLandingArticleProjections(t *testing.T) {
	ctx := t.Context()
	empty := testdb.Rows(Ideas)
	db := testdb.Offline(t, empty, empty, empty, empty, testdb.Rows("landingSlides", bson.M{"_id": "slide"}))
	group := "g"
	langs := []string{"de", "en"}
	if _, err := PublishedArticle(ctx, db.DB, "de", &group, "intro"); err != nil || db.Commands[0].Lookup("filter", "contentKey").StringValue() != "intro" {
		t.Fatal(err)
	}
	if _, err := ArticleTranslations(ctx, db.DB, &group, "intro", langs); err != nil || db.Commands[1].Lookup("filter", "lang", "$in", "1").StringValue() != "en" {
		t.Fatal(err)
	}
	if _, err := LandingLinks(ctx, db.DB, &group, "de"); err != nil || db.Commands[2].Lookup("sort", "_id").AsInt64() != -1 {
		t.Fatal(err)
	}
	if _, err := SitemapArticles(ctx, db.DB, []string{group}, langs); err != nil {
		t.Fatal(err)
	}
	cmd := db.Commands[3]
	fields, err := cmd.Lookup("projection").Document().Elements()
	if err != nil || len(fields) != 4 || cmd.Lookup("projection", "_id").AsInt64() != 0 || cmd.Lookup("filter", "workspaceGroupId", "$in", "1").StringValue() != group {
		t.Fatal(cmd)
	}
	for _, cmd := range db.Commands {
		if !cmd.Lookup("filter", "published").Boolean() || !cmd.Lookup("filter", "trashed", "$ne").Boolean() {
			t.Fatal(cmd)
		}
	}
	rows, err := Slides(ctx, db.DB, &group)
	if err != nil || len(rows) != 1 || rows[0]["id"] != "slide" || rows[0]["_id"] != nil {
		t.Fatal(rows, err)
	}
}
