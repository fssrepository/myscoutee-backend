package service

import (
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-base/server/go/domain/administration/api"
)

func TestStatisticsEvents(t *testing.T) {
	now := time.Date(2026, 1, 7, 0, 0, 0, 0, time.UTC)
	s := statsSnapshot{DailyActivity: map[string]map[string]int64{"!invalid": {}, "2025-01-01": {}}}
	s.applyEvents([]api.AdminTelemetryEvent{
		{}, {EventKey: "profile.registered", Domain: "profiles", ActorUserID: "a", EntityID: "a", Tags: map[string]string{"city": " City ", "topic": "sport", "profileFillPercent": "107"}},
		{EventKey: "profile.registered", Domain: "profiles", EntityID: "b", OccurredAtISO: "2026-01-01T00:00:00Z"},
		{EventKey: "profile.registered", Domain: "profiles"},
		{EventKey: "profile.deleted", EntityID: "b"}, {EventKey: "profile.deleted"}, {EventKey: "profile.deleted", EntityID: "missing"},
		{EventKey: "profile.deleted", EntityID: "a", OccurredAtISO: "invalid"},
		{EventKey: "profile.deleted", EntityID: "invalid", OccurredAtISO: "bad"},
		{EventKey: "rates.synced", ActorUserID: "a", Amount: new(int64(0))},
		{EventKey: "chat.message.sent", ActorUserID: "a", Amount: new(int64(3))},
		{EventKey: "event.created", Domain: "events", EntityID: "e", Tags: map[string]string{"eventType": "gathering"}},
		{EventKey: "event.blocked", Domain: "events", EntityID: "e"},
		{EventKey: "event.deleted", Domain: "events", EntityID: "other"},
		{EventKey: "asset.saved", Domain: "assets", EntityID: "asset"},
		{EventKey: "asset.inactive", Domain: "assets", EntityID: "asset"},
		{EventKey: "asset.saved", Domain: "assets"},
	}, now)
	counts := s.DailyActivity["2026-01-07"]
	if s.HealthLabelKey != "stats.health.good" || counts["registrations"] != 2 || counts["ratings"] != 1 || counts["messages"] != 3 || s.UserActivityCounts["a"] != 5 || s.DepartedUserDurationsDays["b"] != 6 || s.ProfileFillRates["a"] != 100 {
		t.Fatal(s)
	}
	if s.DailyActivity["!invalid"] == nil || s.DailyActivity["2025-01-01"] != nil || len(s.KnownEvents) != 1 || len(s.ActiveEvents) != 0 || len(s.KnownAssets) != 1 || len(s.ActiveAssets) != 0 || s.TopCities["City"] != 1 || s.TopTopics["sport"] != 1 || s.EventTypes["gathering"] != 1 {
		t.Fatal(s)
	}
	s.applyEvents([]api.AdminTelemetryEvent{{EventKey: "admin.user.blocked"}, {EventKey: "report.submitted"}, {EventKey: "feedback.submitted"}, {EventKey: "jobs.failed"}}, now)
	if s.HealthLabelKey != "stats.health.watch" || counts["moderation"] != 4 {
		t.Fatal(s)
	}
	s.applyEvents([]api.AdminTelemetryEvent{{EventKey: "jobs.failed", Amount: new(int64(20))}}, now)
	if s.HealthLabelKey != "stats.health.risk" || s.Attention["jobs.failed"] != 21 {
		t.Fatal(s)
	}
}

func TestMonitoringEventCategories(t *testing.T) {
	now := time.Now()
	for domain, want := range map[string]string{"events": "events", "assets": "assets", "matching": "matching", "chats": "chat", "notifications": "notifications", "profiles": "users", "jobs": "jobs", "": "system"} {
		if got := monitorCategory("other", domain); got != want {
			t.Fatal(domain, got)
		}
	}
	m := monitoringSnapshot{Alerts: map[string]int64{"users": 0}}
	m.applyEvents([]api.AdminTelemetryEvent{{}, {EventKey: "event.member.joined"}, {EventKey: "event.invite"}, {EventKey: "event.created"}, {EventKey: "asset.request"}, {EventKey: "asset.updated"}, {EventKey: "rates.synced"}, {EventKey: "chat.attachment.checked"}, {EventKey: "chat.message.sent"}, {EventKey: "notification.sent"}, {EventKey: "admin.params.changed"}, {EventKey: "admin.notification.rule.changed"}, {EventKey: "jobs.config.saved"}, {EventKey: "job.start"}, {EventKey: "jobs.run.started"}, {EventKey: "jobs.run.completed"}}, now)
	if m.Health != "ok" || m.Nodes["events.members"] != 2 || m.Nodes["jobs.config"] != 3 || m.Nodes["jobs.scheduler"] != 2 || m.Nodes["jobs.audit"] != 1 || m.Nodes["notifications.outbox"] != 1 {
		t.Fatal(m)
	}
	m.applyEvents([]api.AdminTelemetryEvent{{EventKey: "admin.user.blocked"}, {EventKey: "profile.deleted"}, {EventKey: "profile.purge"}, {EventKey: "event.reported"}, {EventKey: "jobs.run.failed", Amount: new(int64(3))}}, now)
	if m.Alerts["users"] != 3 || m.Alerts["events"] != 1 || m.Alerts["jobs"] != 3 || m.Health != "watch" {
		t.Fatal(m)
	}
}
