package dto

import (
	"slices"
	"testing"
)

func TestNormalizeFilterPreferences(t *testing.T) {
	p := UserGameFilterPreferences{Languages: []string{" hu ", " ", "en "}, Interests: []string{" bike "}, AgeMin: new(int32(24))}
	p.Normalize()
	if !slices.Equal(p.Languages, []string{"hu", "en"}) || !slices.Equal(p.Interests, []string{"bike"}) || p.Religions == nil || *p.AgeMin != 24 {
		t.Fatal(p)
	}
}
