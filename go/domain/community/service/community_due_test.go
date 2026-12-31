package service

import (
	"context"
	"errors"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"reflect"
	"strconv"
	"testing"
	"time"

	groups "github.com/fssrepository/myscoutee-backend/go/domain/groups/api"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	jobs "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/service"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestTaskRecurrence(t *testing.T) {
	for _, tc := range []struct{ from, freq, want string }{
		{taskStart, "once", ""},
		{taskStart, "monthly", "2024-02-29T12:30:00.000Z"},
		{taskStart, "quarterly", "2024-04-30T12:30:00.000Z"},
		{"2024-02-29T12:30:00Z", "yearly", "2025-02-28T12:30:00.000Z"},
		{"2024-12-10T12:30:00Z", "monthly", "2025-01-10T12:30:00.000Z"},
	} {
		got, err := nextDue(tc.from, tc.freq)
		if got != tc.want || err != nil {
			t.Fatal(tc, got, err)
		}
	}
	now := time.Now()
	roster := audience{id: "g", accepted: []bson.M{{"userId": "a"}, {"userId": "a"}}, admins: []string{"b"}}
	row := scheduledOccurrence(bson.M{"audienceAll": true}, roster, now)
	if len(row["audienceAccountIds"].(bson.A)) != 1 || row["memberStates"].(bson.M)["b"] != "invited" {
		t.Fatal(row)
	}
	if scheduledOccurrence(bson.M{"audienceAccountIds": bson.A{"left"}}, roster, now) != nil {
		t.Fatal("removed user invited")
	}
}

func TestCreateDueCases(t *testing.T) {
	fail, none, ok := testdb.Failure(), communityRows(), testdb.Written(1)
	saved := communityRows(bson.M{"_id": "existing"})
	for _, tc := range []struct {
		name              string
		steps             []bson.D
		fail              bool
		created, notified int
	}{
		{"scan", nil, true, 0, 0}, {"group", []bson.D{fail}, true, 0, 0},
		{"inactive", []bson.D{none}, false, 0, 0}, {"empty", []bson.D{communityGroup(), none}, false, 0, 0},
		{"group members", []bson.D{communityGroup(), communityMembers(), saved}, false, 0, 1},
		{"existing", []bson.D{saved}, false, 0, 1}, {"malformed", []bson.D{communityRows(bson.M{"title": bson.A{}})}, true, 0, 0},
		{"load", []bson.D{fail}, true, 0, 0}, {"save", []bson.D{none, fail}, true, 0, 0},
		{"duplicate", []bson.D{none, testdb.DuplicateKey(), saved}, false, 0, 1},
		{"notify", []bson.D{saved}, true, 0, 1}, {"date", []bson.D{saved}, true, 0, 1},
		{"advance", []bson.D{saved, fail}, true, 0, 1}, {"concurrent", []bson.D{saved, testdb.Written(0)}, false, 0, 1},
		{"new", []bson.D{none, ok}, false, 1, 1}, {"once", []bson.D{saved}, false, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			task := personalTask()
			switch tc.name {
			case "group", "inactive", "empty", "group members":
				task["communityId"] = "g"
				task["audienceAll"] = true
			case "date":
				task["nextDueAtIso"] = "bad"
			case "once":
				task["frequency"] = "once"
			}
			scan := communityRows(task)
			if tc.name == "scan" {
				scan = fail
			}
			if tc.name == "inactive" {
				scan = communityRows(task, task)
			}
			db := communityDB(t, append([]bson.D{scan}, tc.steps...)...)
			notified := 0
			n, err := CreateDue(t.Context(), db.DB, time.Now(), func(change *CaseChange) error {
				notified++
				if change.Action != "reminder" || change.Conversation.ID == "" {
					t.Fatal(change)
				}
				if tc.name == "notify" {
					return errors.New("notify")
				}
				return nil
			})
			if n != tc.created || (err != nil) != tc.fail || notified != tc.notified {
				t.Fatal(n, err, notified)
			}
			if tc.name == "inactive" && len(db.Commands) != 2 {
				t.Fatal("roster loaded twice")
			}
			if tc.name == "new" {
				inserted := db.Commands[2].Lookup("documents", "0")
				if inserted.Document().Lookup("_id").StringValue() != "scheduled-case:t:"+taskStart || inserted.Document().Lookup("memberStates", "owner").StringValue() != "accepted" {
					t.Fatal(inserted)
				}
			}
			if tc.name == "once" && db.Commands[2].Lookup("updates", "0", "u", "enabled").Boolean() {
				t.Fatal("one-off task enabled")
			}
		})
	}
}

func TestCommunityJobSubscriptions(t *testing.T) {
	t.Setenv("ADMIN_STATS_ENABLED", "false")
	none, fail := communityRows(), testdb.Failure()
	for _, key := range []string{scheduledCasesRule, closeRule} {
		sub, field := scheduledCasesRule, "nextDueAtIso"
		if key == closeRule {
			sub, field = "community-voting", "due"
		}
		cfg := bson.M{"ruleKey": key, "baseGroupId": groups.BaseIDs[1], "enabled": true, "triggerKind": "timed", "timing": bson.M{"mode": "interval", "time": "00:00", "timezone": "UTC", "intervalAmount": 1, "intervalUnit": "minutes"}}
		rule, saved := communityRows(cfg), communityValue(cfg)
		past, future := communityRows(bson.M{field: taskStart}), communityRows(bson.M{field: "2099-12-31T12:00:00Z"})
		run := func(name string, steps []bson.D, failed, scheduled bool) {
			t.Run(key+"/"+name, func(t *testing.T) {
				db := testdb.Offline(t, steps...)
				reg := &jobs.NotificationRuleRegistry{DB: db.DB}
				box := jobs.Outbox{DB: db.DB}
				subs := communitySubscriptions{}
				called := false
				WatchVoting(subs, reg, box)
				WatchScheduledCases(subs, reg, box, func(_ context.Context, c *CaseConversation) error {
					called = true
					if c.ID != "case" {
						t.Fatal(c)
					}
					if name == "sync error" {
						return errors.New("sync failed")
					}
					return nil
				})
				next, err := subs[sub].Run(t.Context())
				if (err != nil) != failed || next.IsZero() == scheduled || len(db.Commands) != len(steps) || called != (name == "sync error" || name == "sync") {
					t.Fatal(next, err, len(db.Commands), len(steps), called)
				}
			})
		}
		run("check", []bson.D{fail}, true, false)
		run("invalid", []bson.D{communityRows(bson.M{field: "bad"})}, true, false)
		run("idle", []bson.D{none}, false, false)
		run("registry", []bson.D{past, fail}, true, false)
		run("other", []bson.D{future, communityRows(bson.M{"ruleKey": key}, bson.M{"ruleKey": key, "baseGroupId": "other"}), future}, false, true)
		run("begin", []bson.D{past, rule, fail}, true, false)
		run("busy", []bson.D{past, rule, none, past}, false, true)
		run("scan", []bson.D{past, rule, rule, saved, fail, saved}, true, false)
		run("finish", []bson.D{past, rule, rule, saved, none, fail}, true, false)
		run("done", []bson.D{past, rule, rule, saved, none, saved, none}, false, false)
		if key == scheduledCasesRule {
			task := personalTask()
			item, existing := communityRows(task), communityRows(bson.M{"_id": "case"})
			run("sync error", []bson.D{past, rule, rule, saved, item, existing, saved}, true, false)
			run("sync", []bson.D{past, rule, rule, saved, item, existing, testdb.Written(1), testdb.Written(1), testdb.Written(1), saved, future}, false, true)
		}
	}
}

func TestVoteClosureBatches(t *testing.T) {
	ctx := t.Context()
	fail, none, group := testdb.Failure(), communityRows(), communityGroup()
	broken := bson.D{{Key: "ok", Value: 1}, {Key: "cursor", Value: bson.M{"id": int64(1), "ns": "test.communityAnnouncements", "firstBatch": bson.A{}}}}
	vote := communityRows(bson.M{"_id": "v", "communityId": "g", "closedAtIso": taskStart})
	for _, tc := range []struct {
		name  string
		steps []bson.D
		fail  bool
		want  int
	}{
		{"cursor", []bson.D{broken, fail, testdb.Written(1)}, true, 0},
		{"groups", []bson.D{vote, fail}, true, 0},
		{"inactive", []bson.D{vote, none}, false, 0},
		{"roster", []bson.D{vote, group, fail}, true, 0},
		{"close", []bson.D{vote, group, group, none, fail}, true, 0},
		{"closed", []bson.D{vote, group, group, none, testdb.Written(1)}, false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			n, err := CloseDueVotes(ctx, db.DB, time.Now(), nil)
			if (err != nil) != tc.fail || n != tc.want || len(db.Commands) != len(tc.steps) {
				t.Fatal(n, err, len(db.Commands))
			}
		})
	}
	rows := []bson.M{}
	for i := range 200 {
		g := "g"
		if i < 50 {
			g = "inactive"
		}
		rows = append(rows, bson.M{"communityId": g, "_id": strconv.Itoa(i), "closedAtIso": taskStart})
	}
	db := communityDB(t, communityRows(rows...), group, group, group, none)
	n, err := CloseDueVotes(ctx, db.DB, time.Now(), nil)
	if err != nil || n != 100 || len(db.Commands) != 105 || db.Commands[104].Lookup("updates", "0", "q", "_id").StringValue() != "149" {
		t.Fatal(n, err, len(db.Commands))
	}
}

func TestVoteCursorDecodeError(t *testing.T) {
	reg := bson.NewRegistry()
	want := errors.New("bad vote")
	reg.RegisterTypeDecoder(reflect.TypeFor[bson.M](), bson.ValueDecoderFunc(func(bson.DecodeContext, bson.ValueReader, reflect.Value) error { return want }))
	row := communityRows(bson.M{})
	db := testdb.Offline(t, row, row).DB.Client().Database("test", options.Database().SetRegistry(reg))
	if _, err := nextClosure(t.Context(), db); !errors.Is(err, want) {
		t.Fatal(err)
	}
	if _, err := CloseDueVotes(t.Context(), db, time.Now(), nil); !errors.Is(err, want) {
		t.Fatal(err)
	}
}
