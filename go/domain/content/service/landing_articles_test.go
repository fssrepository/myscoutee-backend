package service

import (
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"testing"
)

func TestPublishedArticleScope(t *testing.T) {
	group := "myscoutee-work"
	db := testdb.Offline(t, testdb.Rows("ideaPosts", bson.M{"contentKey": "one", "title": "One"}), testdb.Rows("ideaPosts"))
	s := IdeaPosts{DB: db.DB, Group: &group}
	if row, code := s.Article(t.Context(), "hu", "one"); code != 200 || row["title"] != "One" {
		t.Fatal(row, code)
	}
	if _, code := s.Article(t.Context(), "hu", "missing"); code != 404 {
		t.Fatal(code)
	}
	if len(db.Commands) != 2 {
		t.Fatal(db.Commands)
	}
	f := db.Commands[0].Lookup("filter").Document()
	if f.Lookup("contentKey").StringValue() != "one" || f.Lookup("lang").StringValue() != "hu" || f.Lookup("workspaceGroupId").StringValue() != group || !f.Lookup("published").Boolean() || !f.Lookup("trashed", "$ne").Boolean() || f.Lookup("featured").Type != 0 {
		t.Fatal(f)
	}
}
