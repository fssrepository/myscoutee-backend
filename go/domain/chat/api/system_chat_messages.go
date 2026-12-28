package api

import "strings"

var SystemText = map[string]string{
	"system:random-room-welcome": "Welcome! We matched you here by affinity and past interactions. Leave anytime. Set visibility to non-public in Global Settings to stop future Random Rooms.",
}

// Only pre-1.6.2 event notices lack an ID for the participant.
func ArchivedNotice(text string) string {
	for _, action := range []string{
		" joined the event.", " left the event.", " was removed from the event.",
		" was disqualified from the event.", " was reinstated to the event.",
		" was removed from the tournament group.", " was disqualified from the tournament group.",
		" was reinstated to the tournament group.",
	} {
		if strings.HasSuffix(text, action) {
			return "A member" + action
		}
	}
	return text
}
