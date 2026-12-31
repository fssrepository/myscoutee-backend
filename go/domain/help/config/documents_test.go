package config

import (
	"slices"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/groups/api"
)

func TestHelpDocuments(t *testing.T) {
	c := Documents()
	if !slices.Equal(c.Groups, api.BaseIDs) || len(c.Languages) != 4 || c.Language("HU-hu", "") != "hu" || c.Language("", "es-ES") != "es" || !slices.Contains(c.Landing, "landing.consent") || !slices.Contains(c.Landing, "landing.registration") {
		t.Fatal(c)
	}
}
