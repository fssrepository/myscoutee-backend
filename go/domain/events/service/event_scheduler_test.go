package service

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	affinity "github.com/fssrepository/myscoutee-backend/go/domain/affinity/api"
	groups "github.com/fssrepository/myscoutee-backend/go/domain/groups/api"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"github.com/fssrepository/myscoutee-base/server/go/common/redis"
	rules "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/document"
	jobs "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/service"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func TestSchedulePlanMarkers(t *testing.T) {
	ctx := t.Context()
	none, fail, ok := eventRows(), testdb.Failure(), testdb.Written(1)
	indexes := eventRows(bson.M{"name": "leftUserId", "key": bson.M{"leftUserId": 1}})
	for _, steps := range [][]bson.D{{fail}, {indexes, fail}} {
		db := testdb.Offline(t, steps...)
		if err := EnsurePlanIndex(ctx, db.DB); err == nil || len(db.Commands) != len(steps) {
			t.Fatal(err, db.Commands)
		}
	}
	if userFingerprint(nil) != "" {
		t.Fatal("empty fingerprint")
	}
	fp := userFingerprint([]string{"u", "v"})
	for i, steps := range [][]bson.D{{fail}, {none, ok}, {eventRows(bson.M{"fingerprint": fp, "userIds": bson.A{"v"}}), ok}, {eventRows(bson.M{"fingerprint": fp, "userIds": bson.A{"u", "v"}})}} {
		db := testdb.Offline(t, steps...)
		if err := recordPlanMarker(ctx, db.DB, "priority", "invite", "e", "s", []string{"v", "u", "u"}); (err != nil) != (i == 0) || len(db.Commands) != len(steps) {
			t.Fatal(i, err, db.Commands)
		}
		if len(steps) == 2 && db.Commands[1].Lookup("updates", "0", "u", "$set", "userIds", "0").StringValue() != "u" {
			t.Fatal(db.Commands)
		}
	}
}
func TestScheduleCanonicalEvents(t *testing.T) {
	event := func(status string, n int) bson.M {
		return bson.M{"sourceId": "e", "status": status, "acceptedMembers": n}
	}
	db := testdb.Offline(t, eventRows(bson.M{}, event("D", 9), event("D", 8), event("A", 1), event("D", 10), event("A", 3), event("A", 2)))
	rows, err := schedulerEvents(t.Context(), db.DB, bson.M{}, true)
	if err != nil || len(rows) != 1 || rows[0]["acceptedMembers"] != int32(3) {
		t.Fatal(rows, err)
	}
	accepted := bson.M{"userId": "v", "status": "accepted", "role": "Member"}
	db = testdb.Offline(t, eventRows(), eventRows(accepted, bson.M{"userId": "v", "role": "Member", "status": "I"}, bson.M{"userId": "w", "role": "Member", "status": "I"}, bson.M{"userId": "p", "role": "Member", "status": "pending", "requestKind": "join"}))
	p, err := prioritySnapshot(t.Context(), db.DB, bson.M{"sourceId": "e", "capacityTotal": 4, "creatorUserId": "u"})
	if err != nil || p.spots != 2 || !slices.Equal(p.locked, []string{"u", "v", "w"}) || !slices.Equal(p.requests, []string{"p"}) {
		t.Fatal(p, err)
	}
}
func schedulerFixture(fail string, ids ...string) EventScheduler {
	return EventScheduler{
		Campaigns: func(context.Context, *mongo.Database, []string) (map[string]*affinity.GraphSnapshot, error) {
			if fail == "campaigns" {
				return nil, errors.New(fail)
			}
			return map[string]*affinity.GraphSnapshot{}, nil
		},
		Graph: func(context.Context, *mongo.Database, []string) (*affinity.GraphSnapshot, error) {
			if fail == "graph" {
				return nil, errors.New(fail)
			}
			graph := &affinity.GraphSnapshot{Users: ids}
			if len(ids) > 1 {
				graph.Edges = []affinity.Edge{{Left: ids[0], Right: ids[1], Weight: 10}}
			}
			return graph, nil
		},
		Refresh: func(context.Context, *mongo.Database, []string) error {
			if fail == "refresh" {
				return errors.New(fail)
			}
			return nil
		},
	}
}
func TestGeneratePriorityPlans(t *testing.T) {
	t.Setenv("ADMIN_STATS_ENABLED", "false")
	none, fail, ok := eventRows(), testdb.Failure(), testdb.Written(1)
	event := bson.M{"sourceId": "e", "status": "A", "autoInviter": true, "creatorUserId": "u", "capacityTotal": 1}
	active := eventRows(event)
	skipped := eventRows(bson.M{"sourceId": "child", "workspaceGroupId": "space"}, bson.M{"sourceId": "off", "workspaceGroupId": groups.BaseIDs[1]}, bson.M{"sourceId": "inactive", "status": "D", "autoInviter": true})
	noHost := eventRows(bson.M{"sourceId": "e", "status": "A", "autoInviter": true, "capacityTotal": 1})
	for _, tc := range []struct {
		name   string
		steps  []bson.D
		status int
	}{
		{"events", []bson.D{fail}, 503}, {"empty", []bson.D{none}, 200}, {"route", []bson.D{active}, 503}, {"skip", []bson.D{skipped, matchingIDs("space")}, 200}, {"policy error", []bson.D{skipped, fail}, 503},
		{"snapshot", []bson.D{active, fail}, 503}, {"full", []bson.D{active, none, mingleMembers("v")}, 200},
		{"exclusions", []bson.D{active, none, none, fail}, 503}, {"campaigns", []bson.D{active, none, none, none}, 503},
		{"graph", []bson.D{active, none, none, none}, 503}, {"no users", []bson.D{noHost, none, none, none}, 200},
		{"profiles", []bson.D{active, none, none, none, fail}, 503}, {"no weights", []bson.D{active, none, none, none, none}, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			n, status := schedulerFixture(tc.name).GeneratePriorityPlans(t.Context(), jobs.Outbox{DB: db.DB, Routing: eventRouting(tc.name == "route")}, redis.Client{}, bson.M{})
			if n != 0 || status != tc.status || len(db.Commands) != len(tc.steps) {
				t.Fatal(n, status, db.Commands)
			}
		})
	}
	pending := eventRows(bson.M{"role": "Member", "status": "pending", "requestKind": "join", "userId": "p"})
	excluded := eventRows(bson.M{"ownerId": "e", "userId": "x"})
	u, v := bson.M{"userId": "u"}, bson.M{"userId": "v"}
	people := eventRows(u, v, bson.M{"userId": "p"}, bson.M{"userId": "x"}, bson.M{"userId": "other", "workspaceGroupId": "elsewhere"}, bson.M{"userId": "inactive", "profileStatus": "inactive"})
	written := func(more ...bson.D) []bson.D {
		return append([]bson.D{none, people, none, ok, ok, none, none, ok}, more...)
	}
	blocked := eventRows(bson.M{"userId": "v", "blockedUserIds": bson.A{"u"}})
	for _, tc := range []struct {
		name          string
		steps         []bson.D
		status, count int
	}{
		{"no match", nil, 200, 0}, {"permission", []bson.D{fail}, 503, 0}, {"denied", eventPermission(false), 200, 0},
		{"persist", []bson.D{fail}, 503, 0}, {"unknown", []bson.D{none, none}, 200, 0},
		{"refresh", written(), 503, 0}, {"marker", written(fail), 503, 0}, {"notify", written(none, ok, fail), 503, 0},
		{"invite", written(none, ok, blocked), 200, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			steps := []bson.D{active, none, pending, excluded, people}
			if tc.name == "no match" {
				steps[4] = none
			} else if tc.name != "permission" && tc.name != "denied" {
				steps = append(steps, eventPermission(true)...)
			}
			steps = append(steps, tc.steps...)
			db := testdb.Offline(t, steps...)
			n, status := schedulerFixture(tc.name, "u", "v", "x", "p", "missing", "inactive", "other").GeneratePriorityPlans(t.Context(), jobs.Outbox{DB: db.DB, Routing: eventRouting(false)}, redis.Client{}, bson.M{})
			if status != tc.status || n != tc.count || len(db.Commands) != len(steps) {
				t.Fatal(n, status, len(db.Commands), len(steps))
			}
			if n > 0 && db.Commands[18].Lookup("updates", "0", "u", "$set", "userIds", "0").StringValue() != "v" {
				t.Fatal(db.Commands)
			}
		})
	}
}
func TestInvitationGroup(t *testing.T) {
	none, fail := eventRows(), testdb.Failure()
	id := bson.M{"_id": "e"}
	row := eventRows(id)
	active := eventRows(bson.M{"sourceId": "e"})
	for _, tc := range []struct {
		name  string
		steps []bson.D
	}{
		{"route", nil}, {"scan", []bson.D{fail}}, {"cursor", []bson.D{eventCursor(), fail, testdb.Written(1)}}, {"decode", []bson.D{row}}, {"event", []bson.D{row, fail}}, {"sweep", []bson.D{row, active, fail}}, {"plans", []bson.D{none, fail}},
		{"continue", []bson.D{eventRows(id, id, id), none, eventRows(bson.M{"cancelledAtIso": "then"}), active, none, none, none}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			box := jobs.Outbox{DB: db.DB, Routing: eventRouting(tc.name == "route")}
			if tc.name == "decode" {
				box.DB = invalidEventDB(db, 0)
			}
			n, err := (EventScheduler{}).runInvitationGroup(t.Context(), box, redis.Client{}, nil)
			if n != 0 || (err == nil) != (tc.name == "continue") || len(db.Commands) != len(tc.steps) {
				t.Fatal(n, err, db.Commands)
			}
		})
	}
}
func TestSchedulerWatchers(t *testing.T) {
	t.Setenv("ADMIN_STATS_ENABLED", "false")
	ctx := t.Context()
	s := EventScheduler{}
	stream := new(eventStream)
	t.Setenv("EVENTS_WAITLIST_INVITER_ENABLED", "false")
	s.WatchInvitations(stream, nil, jobs.Outbox{})
	if stream.Run != nil {
		t.Fatal(stream)
	}
	none, fail, ok := eventRows(), testdb.Failure(), testdb.Written(1)
	for i, enabled := range []string{"true", ""} {
		t.Setenv("EVENTS_WAITLIST_INVITER_ENABLED", enabled)
		t.Setenv("EVENTS_WAITLIST_INVITER_CHECK_DELAY_MS", []string{"0", "invalid"}[i])
		rule, saved := eventRule(inviteRule)
		db := testdb.Offline(t, rule, rule, saved, saved, none, none, saved)
		s.WatchInvitations(stream, &jobs.NotificationRuleRegistry{DB: db.DB}, jobs.Outbox{DB: db.DB, Routing: eventRouting(false)})
		start := time.Now()
		if next, err := stream.Run(ctx); err != nil || stream.Name != inviteRule || next.Before(start.Add(time.Minute)) || len(db.Commands) != 7 {
			t.Fatal(next, err, db.Commands)
		}
	}
	t.Setenv("EVENTS_SCHEDULER_CHECK_DELAY_MS", "125")
	db := testdb.Offline(t, none)
	s.WatchGroups(stream, &jobs.NotificationRuleRegistry{DB: db.DB}, jobs.Outbox{}, nil)
	if next, err := stream.Run(ctx); err != nil || stream.Name != RandomRule || next.After(time.Now().Add(125*time.Millisecond)) {
		t.Fatal(next, err)
	}
	rule, saved := eventRule("event-tournament-review")
	for i, tail := range [][]bson.D{{ok, saved}, {fail, ok, saved}, {none, none, saved}} {
		db = testdb.Offline(t, append([]bson.D{rule, rule, saved, saved}, tail...)...)
		err := s.RunTournamentReview(ctx, &jobs.NotificationRuleRegistry{DB: db.DB}, jobs.Outbox{DB: db.DB, Routing: eventRouting(i == 0)})
		if (err == nil) != (i == 2) || len(db.Commands) != 4+len(tail) {
			t.Fatal(i, err, db.Commands)
		}
	}
	rule, saved = eventRule(RandomRule)
	db = testdb.Offline(t, rule, rule, saved, saved, matchingIDs("voting"), none, saved)
	if err := s.runRoomJob(ctx, &jobs.NotificationRuleRegistry{DB: db.DB}, jobs.Outbox{DB: db.DB, Routing: eventRouting(false)}, nil, RandomRule); err != nil || len(db.Commands) != 7 {
		t.Fatal(err, db.Commands)
	}
}
func TestUnscopedEventJob(t *testing.T) {
	t.Setenv("ADMIN_STATS_ENABLED", "false")
	cfg := bson.M{"ruleKey": inviteRule, "enabled": true, "triggerKind": "timed", "timing": bson.M{"time": "00:00", "timezone": "UTC", "mode": "interval", "intervalAmount": 1, "intervalUnit": "minutes"}}
	rule, saved := eventRows(cfg), eventValue(cfg)
	db := testdb.Offline(t, rule, rule, saved, saved, saved)
	task := eventJob{key: inviteRule, completed: "ok", execute: func(box jobs.Outbox, run *jobs.JobRun) (int, error) {
		if box.Group != "" || run.Group != nil {
			t.Fatal(box.Group)
		}
		return 0, nil
	}}
	if err := runEventJob(t.Context(), &jobs.NotificationRuleRegistry{DB: db.DB}, jobs.Outbox{Group: "old"}, task); err != nil || len(db.Commands) != 5 {
		t.Fatal(err, db.Commands)
	}
	db = testdb.Offline(t, rule, rule, saved, saved)
	if err := runScheduledGroups(t.Context(), &jobs.NotificationRuleRegistry{DB: db.DB}, jobs.Outbox{Group: "old"}, inviteRule, "failed", func(group *string, box jobs.Outbox) error {
		if box.Group != "" || group != nil {
			t.Fatal(group)
		}
		return nil
	}); err != nil || len(db.Commands) != 4 {
		t.Fatal(err, db.Commands)
	}
}
func TestRandomGroupFilter(t *testing.T) {
	run := &jobs.JobRun{Config: &rules.NotificationRuleConfig{Parameters: []rules.ParameterField{{Key: "jobs.process.randomGroups.sourceEventIds", TextValue: "a,b; c  a"}, {Key: "ignored"}}}}
	for i, steps := range [][]bson.D{nil, {testdb.Failure()}, {eventRows()}} {
		db := testdb.Offline(t, steps...)
		n, u, err := (EventScheduler{}).AssignRandomGroups(t.Context(), jobs.Outbox{DB: db.DB, Routing: eventRouting(i == 0)}, run, nil)
		if n != 0 || u != 0 || (err == nil) != (i == 2) {
			t.Fatal(i, err)
		}
		if i == 2 && db.Commands[0].Lookup("filter", "sourceId", "$in", "2").StringValue() != "c" {
			t.Fatal(db.Commands)
		}
	}
}
