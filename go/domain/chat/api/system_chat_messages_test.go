package api

import "testing"

func TestArchivedNotice(t *testing.T) {
	for text, want := range map[string]string{
		"Alex Morgan joined the event.":                      "A member joined the event.",
		"Alex Morgan was removed from the tournament group.": "A member was removed from the tournament group.",
		"Welcome to the event.":                              "Welcome to the event.",
		"joined the event.":                                  "joined the event.",
	} {
		if got := ArchivedNotice(text); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}
