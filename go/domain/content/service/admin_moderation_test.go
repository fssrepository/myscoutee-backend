package service

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/administration/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	notify "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/api"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func TestModerationDashboard(t *testing.T) {
	id := bson.NewObjectID()
	if reviewID(bson.M{"_id": id}) != id.Hex() {
		t.Fatal("missing report id")
	}
	reports := modRows(bson.M{"userId": "a", "targetUserId": "x", "createdDate": "2025"}, bson.M{"userId": "a", "targetUserId": "x"}, bson.M{"userId": "a", "targetUserId": "y", "createdDate": "2026"}, bson.M{"userId": "a", "targetUserId": "blocked", "resolvedAtIso": "done"}, bson.M{"userId": "a"})
	feedback := modRows(bson.M{"userId": "a", "resolvedAtIso": "done"}, bson.M{"userId": "a"}, bson.M{"userId": "work"})
	users := modRows(bson.M{"userId": "a", "images": bson.A{"avatar"}}, bson.M{"userId": "blocked", "profileStatus": "blocked"}, bson.M{"userId": "other", "profileStatus": "blocked"}, bson.M{"userId": "work", "workspaceGroupId": "myscoutee-work", "profileStatus": "blocked"})
	chats := modRows(bson.M{"id": "c-support-admin-x"}, bson.M{"id": "c-support-admin-x", "ownerUserId": "admin", "unread": 2}, bson.M{"id": "c-support-admin-x", "ownerUserId": "other"})
	steps := []bson.D{modRows(bson.M{"n": 1}), reports, feedback, users, modRows(), chats}
	var m Moderation
	m.Actor.User.ID = "admin"
	m.RefreshCounters = func(context.Context, *mongo.Database) error { return errors.New("refresh failed") }
	for i := range steps {
		trial := append(slices.Clone(steps[:i]), testdb.Failure())
		m.DB = testdb.Offline(t, trial...).DB
		if _, err := m.Dashboard(t.Context(), "open", "solved"); err == nil {
			t.Fatal(i)
		}
	}
	m.DB = testdb.Offline(t, modRows()).DB
	if _, err := m.Dashboard(t.Context(), "", ""); err == nil {
		t.Fatal("expected refresh failure")
	}
	m.RefreshCounters = func(context.Context, *mongo.Database) error { return nil }
	m.DB = testdb.Offline(t, modRows(), modRows(), modRows(), modRows(), modRows()).DB
	m.Actor.Group = new("myscoutee-work")
	if got, err := m.Dashboard(t.Context(), "", ""); err != nil || len(got["reportedUsers"].([]bson.M)) != 0 {
		t.Fatal(got, err)
	}
	m.Actor.Group = nil
	for _, fail := range []string{"x", "blocked", ""} {
		m.ReportedChat = func(_ context.Context, _ *mongo.Database, actor, target, chat, message string) (any, []bson.M, error) {
			if target == fail {
				return nil, nil, errors.New("chat unavailable")
			}
			return "title", nil, nil
		}
		m.DB = testdb.Offline(t, steps...).DB
		out, err := m.Dashboard(t.Context(), "open", "solved")
		if (err != nil) != (fail != "") {
			t.Fatal(fail, err)
		}
		if err != nil {
			continue
		}
		reported := out["reportedUsers"].([]bson.M)
		if len(reported) != 2 || reported[0]["userId"] != "y" || reported[1]["reportCount"] != 2 || reported[1]["supportChatUnread"] != 2 || len(out["feedback"].([]bson.M)) != 1 || len(out["blockedUsers"].([]bson.M)) != 2 || out["reviewCountsByScope"].(map[string]map[string]int)["myscoutee-work"]["feedbackUnresolved"] != 1 {
			t.Fatal(out)
		}
	}
	if !reviewMatches("all", false) {
		t.Fatal("missing all filter")
	}
}

func TestModerateUsers(t *testing.T) {
	t.Setenv("ADMIN_STATS_ENABLED", "false")
	empty, fail, w := modRows(), testdb.Failure(), testdb.Written(1)
	has, target, report := modRows(bson.M{"n": 1}), modRows(bson.M{"_id": "a", "userId": "a"}), modRows(bson.M{"_id": "r", "targetUserId": "a", "userId": "b"})
	work := modRows(bson.M{"workspaceGroupId": "myscoutee-work"})
	m := ModerationActions{}
	m.Actor.User.ID = "admin"
	for _, tc := range []struct {
		name, action, id, report string
		steps                    []bson.D
		status                   int
	}{
		{"empty", "block", "", "", nil, 403}, {"count", "block", "a", "", []bson.D{fail}, 503}, {"no reports", "block", "a", "", []bson.D{empty}, 403},
		{"user", "unblock", "a", "", []bson.D{fail}, 503}, {"gone", "unblock", "a", "", []bson.D{empty}, 404},
		{"report", "warn", "a", "r", []bson.D{has, target, fail}, 503}, {"missing report", "warn", "a", "r", []bson.D{has, target, empty}, 404},
		{"mismatch", "warn", "a", "r", []bson.D{has, target, target}, 400}, {"actor", "warn", "a", "r", []bson.D{has, target, report, fail}, 503},
		{"scope", "warn", "a", "r", []bson.D{has, target, report, work}, 404},
		{"group lookup", "warn", "a", "", []bson.D{has, modRows(bson.M{"workspaceGroupId": "custom"}), fail}, 503},
		{"support", "warn", "a", "", []bson.D{has, target}, 409}, {"warn", "warn", "a", "", []bson.D{has, target}, 200},
		{"save", "warn", "a", "r", []bson.D{has, target, report, target, fail}, 503},
		{"no match", "warn", "a", "r", []bson.D{has, target, report, target, testdb.Written(0)}, 404},
		{"warned", "warn", "a", "r", []bson.D{has, target, report, target, w}, 200},
		{"unknown", "other", "a", "", []bson.D{has, target}, 404}, {"changed", "block", "a", "", []bson.D{has, target}, 200},
		{"unchanged", "block", "a", "", []bson.D{has, target}, 200}, {"restore", "unblock", "a", "", []bson.D{target}, 200}, {"profile", "unblock", "a", "", []bson.D{target}, 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			m.DB = db.DB
			m.Support = func(_ context.Context, user, notice bson.M, state string) int {
				if state != "warned" || notice["adminUserId"] != "admin" || user["userId"] != "a" {
					t.Fatal(user, notice, state)
				}
				if tc.name == "support" {
					return 409
				}
				return 200
			}
			m.Profile = func(_ context.Context, user bson.M, block bool, notice bson.M) (bool, int) {
				if block != (tc.action == "block") || (notice != nil) != block {
					t.Fatal(block, notice)
				}
				if tc.name == "profile" {
					return false, 503
				}
				return tc.name == "changed", 200
			}
			if code := m.Moderate(t.Context(), tc.action, tc.id, dto.AdminActionRequest{ReportID: tc.report}); code != tc.status || len(db.Commands) != len(tc.steps) {
				t.Fatal(code, db.Commands)
			}
		})
	}
	m.Actor.Group = new("myscoutee-work")
	if m.scopeStatus(t.Context(), bson.M{"workspaceGroupId": "myscoutee-work"}) != 200 || m.scopeStatus(t.Context(), bson.M{"workspaceGroupId": "myscoutee-community"}) != 404 {
		t.Fatal("scope mismatch")
	}
}

type feedbackDelivery struct {
	notify.NotificationDelivery
	intent notify.NotificationIntent
	err    error
}

func (d *feedbackDelivery) Enqueue(_ context.Context, i notify.NotificationIntent) (*notify.Receipt, error) {
	d.intent = i
	return nil, d.err
}

func TestModerationResolution(t *testing.T) {
	t.Setenv("ADMIN_STATS_ENABLED", "false")
	fail := testdb.Failure()
	record := modRows(bson.M{"_id": "case", "userId": "u"})
	user := modRows(bson.M{"userId": "u"})
	opened := modValue(bson.M{})
	for _, tc := range []struct {
		name     string
		feedback bool
		resolve  *bool
		steps    []bson.D
		status   int
	}{
		{"missing", false, nil, nil, 400}, {"user", false, nil, []bson.D{record, fail}, 503},
		{"scope", false, nil, []bson.D{record, modRows(bson.M{"workspaceGroupId": "myscoutee-work"})}, 404},
		{"save", false, nil, []bson.D{record, user, fail}, 503}, {"gone", true, nil, []bson.D{record, user, modValue(nil)}, 404},
		{"reopen", false, new(false), []bson.D{record, user, opened}, 200}, {"closed", true, new(true), []bson.D{record, user, modValue(bson.M{"resolvedAtIso": "done"})}, 200},
		{"support", false, nil, []bson.D{record, user, opened}, 409}, {"report", false, nil, []bson.D{record, user, modValue(bson.M{"handle": "Jo"})}, 200},
		{"outbox", true, nil, []bson.D{record, user, opened}, 503}, {"feedback", true, nil, []bson.D{record, user, modValue(bson.M{"subject": "Idea"})}, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			d := &feedbackDelivery{}
			m := ModerationActions{Moderation: Moderation{DB: db.DB}, Outbox: d}
			if tc.name == "outbox" {
				d.err = errors.New("no outbox")
			}
			if tc.name == "feedback" {
				m.Actor.User.Images = []string{"pic"}
			}
			m.Support = func(_ context.Context, u, notice bson.M, state string) int {
				if state != "solved" || tc.name != "report" && tc.name != "support" {
					t.Fatal(state, notice)
				}
				if tc.name == "support" {
					return 409
				}
				return 200
			}
			id := "case"
			if tc.name == "missing" {
				id = ""
			}
			if code := m.Resolve(t.Context(), tc.feedback, id, dto.AdminActionRequest{Resolved: tc.resolve}); code != tc.status {
				t.Fatal(code, db.Commands)
			}
			if tc.name == "feedback" && (d.intent.IconURL != "pic" || d.intent.Title != "Idea" || d.intent.RecipientUserIDs[0] != "u") {
				t.Fatal(d.intent)
			}
			if tc.name == "closed" && d.intent.Type != "" {
				t.Fatal("duplicate notification")
			}
		})
	}
	if err := (ModerationActions{}).feedbackResolved(t.Context(), "case", "", ""); err != nil {
		t.Fatal(err)
	}
}
