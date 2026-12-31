package config

import "testing"

func TestAccountPath(t *testing.T) {
	for path, want := range map[string]bool{
		"/groups": true, "/groups/join": true, "/groups-extra": false, "/integrations/v1": true, "/integrations/v10": false,
		"/auth/login": true, "/auth/me": false, "/auth/me/profile": false, "/auth/me/logout": true, "/auth/me/delete": true, "/auth/me/feedback": true, "/auth/me/partner-invite/claim": true,
	} {
		if got := AccountPath(path); got != want {
			t.Errorf("%s matched %v", path, got)
		}
	}
}
