package config

import "testing"

func TestProductPresentationIncludesChatPoliciesAndActivityCounters(t *testing.T) {
	p := Presentation()
	if p.Channels["group"] != "groupSubEvent" || p.Moderate == nil || p.Restrict == nil || p.MemberPage == nil || p.PresentPage == nil || p.Counters == nil || p.RefreshContactCounts == nil || p.SavedContacts == nil || p.ArchivedNotice == nil || p.SystemText["system:random-room-welcome"] == "" {
		t.Fatal("incomplete chat presentation")
	}
}
