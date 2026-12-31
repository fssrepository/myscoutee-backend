package service

import (
	"maps"
	"testing"

	"github.com/fssrepository/myscoutee-base/server/go/domain/notifications/document"
)

func TestProcessRules(t *testing.T) {
	rule := func(key string, enabled bool, current, last string) document.NotificationRuleConfig {
		return document.NotificationRuleConfig{RuleKey: key, Enabled: &enabled, TriggerKind: "scheduled_process", RunState: &document.RunState{CurrentStatus: current, LastRunStatus: last}}
	}
	rules := []document.NotificationRuleConfig{
		rule("ready", true, "idle", ""), rule("suspended", false, "suspended", ""),
		rule("running", true, "running", ""), rule("failed", true, "completed", "failed"),
		rule("missed", true, "completed", "skipped"), {RuleKey: "event", TriggerKind: "event"},
	}
	failed, counts := processRules(rules, " failed ")
	if !maps.Equal(counts, map[string]int{"all": 5, "active": 2, "suspended": 1, "running": 1, "failed": 2}) ||
		len(failed) != 2 || failed[0].RuleKey != "failed" || failed[1].RuleKey != "missed" {
		t.Fatalf("unexpected totals %v or failed jobs %v", counts, failed)
	}
	if all, _ := processRules(rules, "all"); len(all) != len(rules) {
		t.Fatal("missing event rule")
	}
}

func TestWeeklyRoomSize(t *testing.T) {
	admin := AdminNotifications{}
	for _, key := range []string{"event-random-groups", "event-met-groups"} {
		rule := document.NotificationRuleConfig{RuleKey: key, Parameters: []document.ParameterField{{Key: "jobs.process.randomGroups.minRoomSize", NumberValue: new(2.)}, {Key: "jobs.process.randomGroups.maxRoomSize", NumberValue: new(4.)}, {Key: "jobs.process.randomGroups.requireGenderBalance", TextValue: "false"}}}
		view, err := admin.view(t.Context(), &rule)
		if err != nil {
			t.Fatal(err)
		}
		fields := view["parameters"].([]document.ParameterField)
		if len(fields) != 3 || *fields[0].NumberValue != 6 || *fields[1].NumberValue != 6 || fields[2].TextValue != "true" || !*fields[2].ReadOnly {
			t.Fatal(fields)
		}
		rule.Parameters = fields
		if _, err := admin.view(t.Context(), &rule); err != nil {
			t.Fatal(err)
		}
		rule.Parameters = fields[:1]
		if _, err := admin.view(t.Context(), &rule); err != nil {
			t.Fatal(err)
		}
		for _, limits := range [][2]float64{{0, 0}, {-2, -2}, {5, 5}, {6.5, 6.5}, {6, 8}, {2, 4}} {
			fields[0].NumberValue = &limits[0]
			fields[1].NumberValue = &limits[1]
			rule.Parameters = fields
			if _, status := admin.Save(t.Context(), "owner", "", []document.NotificationRuleConfig{rule}); status != 400 {
				t.Fatal(status)
			}
		}
	}
}
