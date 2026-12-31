package service

import (
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestPromotionalEmailPublicGameRule(t *testing.T) {
	user := bson.M{"profileStatus": "public", "gameSettings": bson.M{"enabled": false}}
	rule := bson.M{"requirePublicProfile": true}
	if qualifies(user, rule, time.Time{}) || !qualifies(user, nil, time.Time{}) {
		t.Fatal("Game off must only affect the public audience")
	}
	delete(user, "gameSettings")
	if !qualifies(user, rule, time.Time{}) {
		t.Fatal("new public profile missing")
	}
}

func TestCampaignAudience(t *testing.T) {
	now := time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC)
	for _, user := range []bson.M{{"status": "D"}, {"status": "i"}, {"profileStatus": "deleted"}, {"profileStatus": "inactive"}, {"profileStatus": "private"}} {
		if qualifies(user, bson.M{"requirePublicProfile": true}, now) {
			t.Fatal(user)
		}
	}
	u := bson.M{"partitionKey": "country: hu ", "completion": 75, "activities": bson.M{"events": 3, "hosting": 1}, "devices": bson.A{bson.M{"lastRegisteredAtIso": "2026-01-01T00:00:00Z"}, bson.M{"lastSeenAtIso": "2026-01-05T00:00:00Z"}}}
	for _, rule := range []bson.M{{"countryCodes": bson.A{"SK"}}, {"minProfileCompletion": 76}, {"maxEventCount": 2}, {"minHostingCount": 2}, {"maxInactiveDays": 4}, {"minInactiveDays": 6}} {
		if qualifies(u, rule, now) {
			t.Fatal(rule)
		}
	}
	if !qualifies(u, bson.M{"countryCodes": bson.A{nil, "", "sk", "HU"}, "minInactiveDays": 5, "maxInactiveDays": 5}, now) || qualifies(nil, bson.M{"maxInactiveDays": 10}, now) {
		t.Fatal(u)
	}
	for _, tc := range []struct {
		device bson.M
		want   bool
	}{
		{bson.M{"firebaseToken": "f"}, false}, {bson.M{"huaweiToken": "h"}, false}, {bson.M{"firebaseToken": "f", "notificationsEnabled": false}, true}, {bson.M{}, true},
	} {
		if qualifies(bson.M{"devices": bson.A{tc.device}}, bson.M{"requireMissingRegisteredDevice": true}, now) != tc.want {
			t.Fatal(tc)
		}
	}
}

func TestCampaignLinks(t *testing.T) {
	labels := messageLabels{"email.campaign.greeting": "Friend", "email.campaign.open": "Open {product}"}
	for _, tc := range []struct{ path, want string }{
		{"", "https://site/game?"}, {"/go", "https://site/go?"}, {"https://example/path?q=1", "https://example/path?q=1&"}, {"http://example", "http://example?"},
	} {
		vars := campaignVariables(bson.M{"ruleKey": "offer", "ctaPath": tc.path, "templateVariables": bson.M{"@cta_label": "open"}}, nil, "https://site", nil, map[string]string{"productName": "Site"}, labels)
		if vars["cta_url"] != tc.want+"utm_source=email&utm_medium=promotional&utm_campaign=offer" || vars["firstName"] != "Friend" || vars["ctaLabel"] != "Open Site" {
			t.Fatal(vars)
		}
	}
	vars := campaignVariables(bson.M{"templateVariables": bson.M{"{{ ctaLabel }}": "Go", "value": "hello", "{{broken": "bad", "@": "ignored"}}, bson.M{"name": "Ada Example", "partitionKey": "country:sk"}, "", map[string]string{"SK": "Slovakia"}, nil, labels)
	if vars["cta_label"] != "Go" || vars[""] != "" || vars["firstName"] != "Ada" || vars["countryName"] != "Slovakia" {
		t.Fatal(vars)
	}
}
