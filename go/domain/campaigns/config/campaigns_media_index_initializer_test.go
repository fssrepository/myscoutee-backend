package config

import (
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"testing"
)

func TestCampaignIndexesCoverWorkspaceAndMedia(t *testing.T) {
	db := testdb.Offline(t, testdb.Failure(), testdb.Written(1))
	if EnsureIndexes(t.Context(), db.DB) == nil {
		t.Fatal("failed index ignored")
	}
	if err := EnsureIndexes(t.Context(), db.DB); err != nil {
		t.Fatal(err)
	}
	indexes := db.Commands[1].Lookup("indexes")
	if indexes.Array().Index(0).Document().Lookup("key", "updatedAtIso").AsInt64() != -1 || !db.Commands[1].Lookup("indexes", "2", "sparse").Boolean() || db.Commands[1].Lookup("indexes", "1", "key", "imageUrls").AsInt64() != 1 {
		t.Fatal(indexes)
	}
}
