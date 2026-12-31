package service

import (
	"encoding/json"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"github.com/fssrepository/myscoutee-base/server/go/domain/notifications/document"
	jobs "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/service"
	"github.com/fssrepository/myscoutee-base/server/go/domain/platform/config"
	platform "github.com/fssrepository/myscoutee-base/server/go/domain/platform/service"
)

func TestRetryOutcomeRequiresValidAttemptAndTimestamp(t *testing.T) {
	for _, tc := range []struct {
		started string
		attempt int
		result  string
	}{
		{"bad", 2, "completed"}, {started, 1, "completed"}, {started, 4, "failed"}, {started, 2, "unknown"},
	} {
		if err := RecordRetryOutcome(t.Context(), jobs.JobRule{}, tc.started, tc.attempt, tc.result, ""); err == nil {
			t.Error(tc)
		}
	}
}

const started = "2026-01-01T10:00:00Z"

func TestRetryHistoryAndCurrentRunHaveIndependentGuards(t *testing.T) {
	success := bson.D{{Key: "ok", Value: 1}, {Key: "value", Value: bson.M{"ruleKey": "job", "baseGroupId": "g"}}}
	stale := bson.D{{Key: "ok", Value: 1}, {Key: "value", Value: nil}}
	for _, tc := range []struct {
		result, status string
		replies        []bson.D
		fail, publish  bool
	}{
		{"completed", "completed", []bson.D{testdb.Written(1), success}, false, true},
		{"retry", "failed", []bson.D{testdb.Written(0), stale}, false, false},
		{"failed", "failed", []bson.D{testdb.Written(1), testdb.Failure()}, true, false},
		{"completed", "completed", []bson.D{testdb.Failure()}, true, false},
	} {
		db := testdb.Offline(t, tc.replies...)
		group := "g"
		job := jobs.JobRule{Registry: &jobs.NotificationRuleRegistry{DB: db.DB}, Group: &group, Key: "job"}
		stream, stop := job.Registry.Subscribe(&group)
		err := RecordRetryOutcome(t.Context(), job, started, 2, tc.result, "result")
		stop()
		if (err != nil) != tc.fail || len(db.Commands) != len(tc.replies) {
			t.Fatal(err, db.Commands)
		}
		entry := db.Commands[0].Lookup("updates", "0").Document()
		push := entry.Lookup("u", "$push", "runHistory").Document()
		id := "retry:" + started + ":2"
		if entry.Lookup("q", "runHistory.id", "$ne").StringValue() != id || push.Lookup("$each", "0", "id").StringValue() != id || push.Lookup("$slice").AsInt64() != 12 || push.Lookup("$each", "0", "status").StringValue() != tc.status {
			t.Fatal(entry)
		}
		if len(db.Commands) == 2 {
			q := db.Commands[1].Lookup("query").Document()
			if q.Lookup("runState.startedAtIso").StringValue() != started || q.Lookup("$or", "1", "runState.lastRetryAttempt", "$lt").AsInt64() != 2 || q.Lookup("baseGroupId").StringValue() != group {
				t.Fatal(q)
			}
		}
		select {
		case data := <-stream:
			var v struct{ RuleKey string }
			if !tc.publish || json.Unmarshal(data, &v) != nil || v.RuleKey != "job" {
				t.Fatal(string(data))
			}
		default:
			if tc.publish {
				t.Fatal("missing runtime notification")
			}
		}
	}
}

func TestAdminSaveAndStateFailures(t *testing.T) {
	t.Setenv("ADMIN_STATS_ENABLED", "false")
	const c = document.NotificationRuleConfigCollection
	incoming := []document.NotificationRuleConfig{{RuleKey: "event-random-groups"}}
	rules := testdb.Rows(c, bson.M{"ruleKey": "event-random-groups", "triggerKind": "scheduled_process", "enabled": true})
	save := bson.D{{Key: "ok", Value: 1}, {Key: "value", Value: bson.M{"ruleKey": "event-random-groups"}}}
	for _, tc := range []struct {
		name    string
		input   []document.NotificationRuleConfig
		replies []bson.D
		code    int
	}{
		{"lookup failure", incoming, []bson.D{testdb.Failure()}, 503},
		{"different rule", []document.NotificationRuleConfig{{RuleKey: "event-auto-inviter"}}, []bson.D{testdb.Failure()}, 503},
		{"unknown rule", incoming, []bson.D{testdb.Rows(c)}, 400},
		{"state failed", nil, []bson.D{testdb.Failure()}, 503},
		{"task failure", nil, []bson.D{testdb.Rows(c, bson.M{"ruleKey": "scheduled-messages"}), testdb.Failure()}, 503},
		{"template failure", nil, []bson.D{rules, testdb.Failure()}, 503},
		{"saved", incoming, []bson.D{rules, save, rules, rules, testdb.Rows("emailTemplates", bson.M{"templateKey": "ok"})}, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.replies...)
			a := AdminNotifications{Registry: &jobs.NotificationRuleRegistry{DB: db.DB}}
			state, code := a.Save(t.Context(), "actor", "invalid", tc.input)
			if code != tc.code || len(db.Commands) != len(tc.replies) {
				t.Fatal(code, state, db.Commands)
			}
			if code == 200 {
				if state["rules"].([]bson.M)[0]["adminManageable"] != true || state["filterCounts"].(map[string]int)["active"] != 1 || db.Commands[1].Lookup("update", "$set", "updatedUser").StringValue() != "actor" {
					t.Fatal(state, db.Commands)
				}
			} else if state != nil {
				t.Fatal(state)
			}
		})
	}
	if scheduledEventRule("unknown") {
		t.Fatal("unknown event job")
	}
}

func TestRuntimeRuleDefaultsAndTaskResults(t *testing.T) {
	const c = document.NotificationRuleConfigCollection
	db := testdb.Offline(t, testdb.Failure(), testdb.Rows(c), testdb.Rows(c, bson.M{"ruleKey": "scheduled-messages"}), testdb.Rows("scheduledMessageTasks", bson.M{"taskKey": "mail"}))
	a := AdminNotifications{Registry: &jobs.NotificationRuleRegistry{DB: db.DB}}
	if r, err := a.Runtime(t.Context(), "missing"); err == nil || r != nil {
		t.Fatal(r, err)
	}
	if r, err := a.Runtime(t.Context(), "missing"); err != nil || r != nil {
		t.Fatal(r, err)
	}
	r, err := a.Runtime(t.Context(), " scheduled-messages ")
	if err != nil || r["taskResults"].([]bson.M)[0]["taskKey"] != "mail" || db.Commands[2].Lookup("filter", "ruleKey").StringValue() != "scheduled-messages" {
		t.Fatal(r, err)
	}
	n := int32(-2)
	enabled := true
	manage := false
	rule := document.NotificationRuleConfig{RuleKey: "event-met-groups", TriggerKind: "scheduled_process", Enabled: &enabled, AdminManageable: &manage,
		RunState: &document.RunState{PendingCount: &n, CurrentStatus: "suspended"}, Channels: &document.DeliveryChannels{}, Timing: &document.Timing{}, Message: &document.MessageTemplate{}, ScheduleSlots: []*document.ScheduleSlot{}, RunHistory: []document.RunHistoryEntry{},
		Parameters: []document.ParameterField{{}, {Options: []document.ParameterOption{}}}}
	view, err := a.view(t.Context(), &rule)
	if err != nil || view["adminManageable"] != false || view["runState"].(bson.M)["pendingCount"] != int32(0) || rule.Parameters[0].Options == nil {
		t.Fatal(view, err)
	}
	selected, counts := processRules([]document.NotificationRuleConfig{rule, {TriggerKind: "scheduled_process"}}, "active")
	if len(selected) != 1 || selected[0].RuleKey != rule.RuleKey || counts["suspended"] != 2 {
		t.Fatal(counts)
	}
}

func TestRoleNotificationsSkipNonMemberProfilesAndSurfaceLookupFailures(t *testing.T) {
	db := testdb.Offline(t, testdb.Rows("appSettings", bson.M{"adminEmails": bson.A{"admin@example.org"}}), testdb.Failure(), testdb.Failure(), testdb.Failure())
	p := jobs.RolePublisher{Outbox: jobs.Outbox{DB: db.DB}, Config: &config.Runtime{OperatorUser: "operator@example.org"}, Settings: platform.NewSettings(t.Context(), db.DB, nil)}
	for _, profile := range []bson.M{{"operator": true}, {"email": " admin@example.org "}, {"workspaceGroupId": " work "}, {"accountUserId": "parent"}} {
		profile["userId"] = "member"
		if err := MemberJoined(t.Context(), p, profile); err != nil || len(db.Commands) != 1 {
			t.Fatal(profile, err)
		}
	}
	if err := MemberJoined(t.Context(), p, bson.M{"userId": "member"}); err == nil {
		t.Fatal("member lookup error lost")
	}
	for _, report := range []bool{false, true} {
		if err := ModerationSubmitted(t.Context(), p, report, "item"); err == nil {
			t.Fatal("moderation lookup error lost")
		}
	}
	if len(db.Commands) != 4 {
		t.Fatal(db.Commands)
	}
	for i, cmd := range db.Commands[1:] {
		emails, _ := cmd.Lookup("filter", "email", "$in").Array().Values()
		if (len(emails) == 2) != (i == 0) || len(emails) == 0 {
			t.Fatal(cmd)
		}
	}
}
