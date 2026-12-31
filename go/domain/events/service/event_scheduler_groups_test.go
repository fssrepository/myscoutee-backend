package service

import (
	"context"
	"slices"
	"testing"
	"time"

	affinity "github.com/fssrepository/myscoutee-backend/go/domain/affinity/api"
	"github.com/fssrepository/myscoutee-backend/go/domain/events/algorithm"
	"github.com/fssrepository/myscoutee-backend/go/domain/events/algorithm/gen"
	"github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	accountdoc "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/document"
	rules "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/document"
	jobs "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/service"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func TestMaterializeRoom(t *testing.T) {
	ctx := t.Context()
	none, fail, ok := eventRows(), testdb.Failure(), testdb.Written(1)
	prev := eventRows(bson.M{"_id": "r", "version": 2, "rating": 3.0, "acceptedMembers": 1})
	roster := mingleMembers("u")
	if same, _ := exactMembership([]bson.M{{"userId": "u", "status": "accepted", "organizerOnly": true}}, []string{"u"}); same {
		t.Fatal("organizer counted")
	}
	s := EventScheduler{}
	if _, status := s.MaterializeRoom(ctx, nil, nil, gen.GroupPlan{}, false); status != 409 {
		t.Fatal(status)
	}
	for _, tc := range []struct {
		name   string
		steps  []bson.D
		status int
	}{
		{"lookup", []bson.D{fail}, 503}, {"roster", []bson.D{prev, fail}, 503}, {"members", []bson.D{prev, none, fail}, 503},
		{"duplicate", []bson.D{none, roster, testdb.DuplicateKey()}, 409}, {"conflict", []bson.D{prev, roster, testdb.Written(0)}, 409},
		{"update", []bson.D{prev, roster, fail}, 503}, {"refresh", []bson.D{none, none, none, ok, ok}, 503},
		{"runtime", []bson.D{prev, roster, ok, fail}, 503}, {"replay", []bson.D{prev, roster, ok, none, ok}, 200},
		{"tournament", []bson.D{none, none, none, ok, ok}, 200}, {"remove", []bson.D{none, roster, none, ok, ok, none, ok}, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			plan := gen.GroupPlan{Target: gen.GroupTarget{OwnerID: "r"}, Members: []string{"u", "u"}}
			if tc.name == "remove" {
				plan.Members = nil
			}
			tour := tc.name == "tournament"
			a, status := schedulerFixture(tc.name).MaterializeRoom(ctx, db.DB, bson.M{"sourceId": "e"}, plan, tour)
			if status != tc.status || len(db.Commands) != len(tc.steps) {
				t.Fatal(status, len(db.Commands))
			}
			if status == 200 {
				body, kind := a.Welcome(nil)
				if body == "" || tour != (kind == "tournament-room-welcome") || a.Changed == (tc.name == "replay") {
					t.Fatal(a, kind)
				}
				if tour && (a.Room["parentEventId"] != "e" || a.Room["full"] != true || a.Room["rating"] != 0.0) {
					t.Fatal(a)
				}
				if tc.name == "replay" && (a.Room["rating"] != 3.0 || a.Room["version"] != int64(3)) {
					t.Fatal(a)
				}
			}
		})
	}
}
func scheduledStage(id string) bson.M {
	return bson.M{"id": id, "capacityMax": 2, "tournamentGroupCapacityMin": 2, "tournamentGroupCapacityMax": 2, "tournamentAdvancePerGroup": 1, "tournamentLeaderboardType": "Score"}
}
func scheduledEvent(stages ...any) bson.M {
	return bson.M{"sourceId": "e", "status": "A", "capacityMax": 2, "subEvents": bson.A(stages)}
}
func scheduledRoster(owner string, ids ...string) bson.D {
	var rows []bson.M
	for _, uid := range ids {
		rows = append(rows, bson.M{"ownerId": owner, "userId": uid, "role": "Member", "status": "accepted"})
	}
	return eventRows(rows...)
}
func scheduledProfiles() bson.D {
	return eventRows(bson.M{"userId": "u", "profileStatus": "public", "gender": "Man", "gameSettings": bson.M{"met": true, "excludeAfterSecondMeeting": true}}, bson.M{"userId": "v", "profileStatus": "public", "gender": "Woman", "gameSettings": bson.M{"met": true}})
}
func TestStagePoolEligibility(t *testing.T) {
	first, next := scheduledStage("s"), scheduledStage("next")
	first["stageStatus"] = "F"
	state := dto.EventLeaderboardState{Groups: []rankingGroup{{AdvancingMemberIDs: []string{"a", "a"}, Members: []rankingPlayer{{MemberID: "a"}, {MemberID: "v"}}}}}
	p := stagePool{event: scheduledEvent(first, next), stages: []bson.M{first, next}, accepted: []string{"u", "v"}, scores: map[string]dto.EventLeaderboardState{"s": state}}
	if !slices.Equal(p.eligible(0), []string{}) || !slices.Equal(p.eligible(1), []string{"a"}) || !slices.Equal(stageParticipants(state), []string{"a", "v"}) {
		t.Fatal(p)
	}
	next["tournamentLeaderboardType"] = ""
	delete(next, "tournamentGroupCapacityMax")
	delete(next, "tournamentGroupCapacityMin")
	if !slices.Equal(p.eligible(1), p.accepted) {
		t.Fatal(p)
	}
	for _, tc := range []struct {
		a, b bson.M
		ok   bool
	}{
		{nil, next, false}, {first, nil, false}, {bson.M{"id": "a"}, next, false}, {first, next, false}, {scheduledStage("s"), scheduledStage("n"), false},
		{first, bson.M{"id": "n", "tournamentLeaderboardType": "score", "stageStatus": "RS"}, true},
		{first, bson.M{"id": "n", "tournamentLeaderboardType": "score", "stageStatus": "F"}, false},
		{first, bson.M{"id": "n", "tournamentLeaderboardType": "score", "stageStatusUpdatedAt": "now"}, false},
		{first, bson.M{"id": "n", "tournamentLeaderboardType": "score", "stageFinalizedAt": "now"}, false},
		{first, scheduledStage("n"), true},
	} {
		if advancementStage(tc.a, tc.b) != tc.ok {
			t.Fatal(tc)
		}
	}
}
func TestEventStageKeepsOwnRoomLimits(t *testing.T) {
	for _, limits := range []algorithm.GroupRange{{Min: 3, Max: 3}, {Min: 2, Max: 4}} {
		stage := scheduledStage("s")
		stage["capacityMax"] = 6
		stage["tournamentGroupCapacityMin"] = limits.Min
		stage["tournamentGroupCapacityMax"] = limits.Max
		event := scheduledEvent(stage)
		event["capacityMin"], event["capacityMax"] = 6, 6
		targets, err := assignmentTargets(t.Context(), nil, event, stage, true, false, "")
		if err != nil || len(targets) != 2 {
			t.Fatal(limits, targets, err)
		}
		for _, target := range targets {
			if target.Range != limits {
				t.Fatal(limits, target)
			}
		}
	}
}

func TestGroupTargets(t *testing.T) {
	ctx := t.Context()
	stage := scheduledStage("s")
	id := roomOwner("e", "s", "s:group:1") + ":r"
	db := testdb.Offline(t, scheduledRoster(id, "u"))
	got, err := assignmentTargets(ctx, db.DB, scheduledEvent(stage), stage, true, true, ":r")
	if err != nil || len(got) != 1 || got[0].OwnerID != id || got[0].Range != (algorithm.GroupRange{Min: 2, Max: 2}) || !slices.Equal(got[0].Locked, []string{"u"}) {
		t.Fatal(got, err)
	}
	if _, err = assignmentTargets(ctx, testdb.Offline(t, testdb.Failure()).DB, scheduledEvent(stage), stage, false, true, ""); err == nil {
		t.Fatal("anchors")
	}
	if _, err = assignmentTargets(ctx, nil, bson.M{"subEventDefinitions": bson.A{"bad"}}, stage, false, false, ""); err == nil {
		t.Fatal("invalid definitions")
	}
	if items, err := assignmentTargets(ctx, nil, nil, nil, false, false, ""); err != nil || len(items) != 0 {
		t.Fatal(items, err)
	}
	for _, limits := range [][2]int{{0, 1}, {1, 0}, {2, 1}} {
		db = testdb.Offline(t, eventRows(bson.M{"tables": bson.A{bson.M{"tableNumber": 1}}}))
		got, err = assignmentTargets(ctx, db.DB, bson.M{"mode": "Mingle", "sourceId": "e"}, bson.M{"id": "mingle-round-1", "tournamentGroupCapacityMin": limits[0], "tournamentGroupCapacityMax": limits[1]}, false, false, "")
		if err != nil || (len(got) > 0) != (limits[0]*limits[1] > 0) || len(got) > 0 && got[0].Range.Min != 1 {
			t.Fatal(got, err)
		}
	}
}
func matchingIDs(ids ...string) bson.D {
	return bson.D{{Key: "ok", Value: 1}, {Key: "values", Value: ids}}
}

func TestStageBatch(t *testing.T) {
	none, fail, profiles, roster := eventRows(), testdb.Failure(), scheduledProfiles(), scheduledRoster("e", "u", "v")
	simple := scheduledEvent("bad", bson.M{"id": "a"}, bson.M{})
	active := eventRows(simple)
	private := scheduledEvent(bson.M{"id": "private"})
	private["workspaceGroupId"] = "space"
	campaign := scheduledEvent(bson.M{"id": "campaign"})
	campaign["campaignId"] = "c"
	other := scheduledEvent(bson.M{"id": "other"})
	other["sourceId"] = "other"
	other["campaignId"] = "d"
	campaigns := eventRows(campaign, other)
	for _, tc := range []struct {
		name  string
		mode  groupMode
		steps []bson.D
		count int
	}{
		{"route", publicGroupMode, []bson.D{active}, -1}, {"runtime", publicGroupMode, []bson.D{active, fail}, -1},
		{"roster", publicGroupMode, []bson.D{active, none, fail}, -1},
		{"skip", publicGroupMode, []bson.D{eventRows(private, bson.M{"sourceId": "d", "status": "D"}), matchingIDs("space"), none, roster}, 0},
		{"empty", publicGroupMode, []bson.D{eventRows(scheduledEvent()), none, roster}, 0},
		{"definitions", publicGroupMode, []bson.D{eventRows(bson.M{"status": "A", "sourceId": "e", "subEventDefinitions": bson.A{"bad"}}), none, roster}, -1},
		{"scores", publicGroupMode, []bson.D{eventRows(scheduledEvent(scheduledStage("s"))), none, roster, fail}, -1},
		{"no handoff", scoreGroupMode, []bson.D{active, none, roster}, 0}, {"not enough", publicGroupMode, []bson.D{active, none, none}, 0},
		{"profiles", publicGroupMode, []bson.D{active, none, roster, fail}, -1}, {"ineligible", publicGroupMode, []bson.D{active, none, roster, eventRows(bson.M{"userId": "u"})}, 0},
		{"friendships", publicGroupMode, []bson.D{active, none, roster, profiles, fail}, -1},
		{"met", publicGroupMode, []bson.D{active, none, roster, profiles, eventRows(bson.M{"leftUserId": "u", "rightUserId": "v", "firstEventId": "a", "lastEventId": "b"})}, 1},
		{"graph", tournamentGroupMode, []bson.D{active, none, roster, profiles}, -1},
		{"campaigns", tournamentGroupMode, []bson.D{campaigns, none, roster, profiles}, -1},
		{"campaign", tournamentGroupMode, []bson.D{campaigns, none, roster, profiles}, 1},
		{"policy error", tournamentGroupMode, []bson.D{eventRows(private), fail}, -1},
		{"disabled", tournamentGroupMode, []bson.D{eventRows(private), matchingIDs("other"), none, roster, profiles}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			s := schedulerFixture(tc.name, "u", "v")
			if tc.name == "campaign" {
				s.Campaigns = func(context.Context, *mongo.Database, []string) (map[string]*affinity.GraphSnapshot, error) {
					return map[string]*affinity.GraphSnapshot{"c": {Edges: []affinity.Edge{{Left: "u", Right: "v", Weight: 4}}}}, nil
				}
			}
			round := roomRound{met: tc.name == "met" || tc.name == "friendships", balance: tc.name == "met"}
			batch, err := s.loadStages(t.Context(), jobs.Outbox{DB: db.DB, Routing: eventRouting(tc.name == "route")}, nil, bson.M{}, tc.mode, round)
			if (err != nil) != (tc.count < 0) || err == nil && len(batch.pools) != tc.count || len(db.Commands) != len(tc.steps) {
				t.Fatal(err, len(batch.pools), len(db.Commands))
			}
			if tc.count == 1 {
				planner, kinds := batch.planner(batch.pools[0])
				if tc.name == "disabled" && (len(planner.Weights) != 2 || kinds != nil) || tc.name == "campaign" && planner.Weights["u"]["v"] != 4 || tc.name == "met" && (kinds["u"] != "man" || planner.Met["u"]["v"]) {
					t.Fatal(planner, kinds)
				}
			}
		})
	}
	history := []accountdoc.UserFriendship{{LeftUserID: "a", RightUserID: "b"}, {LeftUserID: "a", RightUserID: "c", FirstEventID: "x"}}
	if p := previousPairs(history, true, nil); !p["a"]["b"] || !p["a"]["c"] {
		t.Fatal(p)
	}
}
func TestScheduledRoundSlots(t *testing.T) {
	now := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	future := &rules.ScheduleSlot{Frequency: "one-time", Date: "2026-01-02", Time: "10:00", Timezone: "UTC"}
	run := &jobs.JobRun{JobRule: jobs.JobRule{Key: MetRule}, Started: now, Config: &rules.NotificationRuleConfig{ScheduleSlots: []*rules.ScheduleSlot{nil, future, {Enabled: new(false)}}}}
	if r := scheduledRoomRound(run); r.suffix != ":"+MetRule {
		t.Fatal(r)
	}
}

func TestRoomPlans(t *testing.T) {
	none, fail, ok := eventRows(), testdb.Failure(), testdb.Written(1)
	roster, profiles := scheduledRoster("e", "u", "v"), scheduledProfiles()
	stage := scheduledStage("s")
	event := eventRows(scheduledEvent(stage))
	room := roomOwner("e", "s", "s:group:1")
	history := scheduledRoster(groupOwner("e", "s", "s:group:1"), "u", "v")
	saved := func(tail ...bson.D) []bson.D {
		return append([]bson.D{none, none, none, none, testdb.Written(2), ok}, tail...)
	}
	for _, tc := range []struct {
		name            string
		tail            []bson.D
		status, notices int
	}{
		{"anchor", []bson.D{fail}, 503, 0}, {"incomplete", nil, 500, 0}, {"materialize", []bson.D{none, fail}, 503, 0},
		{"chat", saved(), 409, 0}, {"marker", saved(fail), 503, 0}, {"created", saved(none, ok), 200, 1},
		{"same", []bson.D{scheduledRoster(room, "u", "v"), eventRows(bson.M{"version": 1}), mingleMembers("u", "v"), ok, none, ok}, 200, 0},
		{"empty", []bson.D{none, none, mingleMembers("v"), none, ok, ok, none, ok}, 200, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			steps := []bson.D{event, none, roster, none, none, profiles}
			if tc.name == "incomplete" {
				steps[0] = eventRows(scheduledEvent(bson.M{"id": "s", "tournamentGroupCapacityMin": 3, "tournamentGroupCapacityMax": 3, "capacityMax": 3}))
				steps = append(steps, none)
			}
			if tc.name == "empty" {
				steps = []bson.D{event, none, scheduledRoster("e", "z"), event, none, none, none, history, profiles, profiles}
			}
			db := testdb.Offline(t, append(steps, tc.tail...)...)
			sync := func(_ context.Context, a RoomAssignment, body, kind string) int {
				if kind != "tournament-room-welcome" || body == "" {
					t.Fatal(a, kind)
				}
				if tc.name == "chat" {
					return 409
				}
				return 200
			}
			s := schedulerFixture("", "u", "v")
			notices, status := s.GenerateRandomPlans(t.Context(), jobs.Outbox{DB: db.DB, Routing: eventRouting(false)}, nil, bson.M{}, true, sync)
			if status != tc.status || len(notices) != tc.notices || len(db.Commands) != len(steps)+len(tc.tail) {
				t.Fatal(status, len(notices), len(db.Commands), len(steps)+len(tc.tail))
			}
			if tc.notices > 0 && (!slices.Equal(notices[0].RecipientUserIDs, []string{"u", "v"}) || notices[0].EntityID != room) {
				t.Fatal(notices)
			}
		})
	}
}
func TestEventScopedRoomPlans(t *testing.T) {
	none, fail, ok := eventRows(), testdb.Failure(), testdb.Written(1)
	roster, profiles := scheduledRoster("e", "u", "v"), scheduledProfiles()
	// An explicit event uses the stage capacity even if the weekly job seats six.
	run := &jobs.JobRun{Config: &rules.NotificationRuleConfig{Parameters: []rules.ParameterField{
		{Key: "jobs.process.randomGroups.sourceEventIds", TextValue: "e"},
		{Key: "jobs.process.randomGroups.minRoomSize", NumberValue: new(6.)},
		{Key: "jobs.process.randomGroups.maxRoomSize", NumberValue: new(6.)},
	}}}
	sync := func(_ context.Context, a RoomAssignment, body, kind string) int {
		if kind != "random-room-welcome" || body == "" {
			t.Fatal(a, kind)
		}
		return 200
	}
	blocked := eventRows(bson.M{"userId": "v", "blockedUserIds": bson.A{"scheduler"}}, bson.M{"userId": "u", "blockedUserIds": bson.A{"scheduler"}})
	for _, tc := range []struct {
		name  string
		steps []bson.D
		count int
	}{
		{"opted out", []bson.D{eventRows(scheduledEvent(bson.M{"id": "s"})), none, roster, eventRows(bson.M{"userId": "u", "profileStatus": "public"})}, 0},
		{"second round without id", []bson.D{eventRows(scheduledEvent(bson.M{"stageStatus": "F"}, bson.M{})), none, roster, profiles}, 0},
		{"inactive", []bson.D{eventRows(scheduledEvent(bson.M{"stageStatus": "F"}, bson.M{"id": "s", "stageStatus": "RS"}, bson.M{"id": "x"})), none, roster, profiles}, 0},
		{"notify", []bson.D{fail}, -1}, {"ready", []bson.D{blocked}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			steps := tc.steps
			if tc.count != 0 {
				steps = append([]bson.D{eventRows(scheduledEvent(scheduledStage("s"))), none, roster, none, none, profiles, none, none, none, none, testdb.Written(2), ok, none, ok, none, ok}, steps...)
			}
			db := testdb.Offline(t, steps...)
			n, u, err := schedulerFixture("", "u", "v").AssignRandomGroups(t.Context(), jobs.Outbox{DB: db.DB, Routing: eventRouting(false)}, run, sync)
			if (err != nil) != (tc.count < 0) || err == nil && (n != tc.count || u != n*2) || len(db.Commands) != len(steps) {
				t.Fatal(n, u, err, len(db.Commands), len(steps))
			}
		})
	}
}
func TestOutcomePublication(t *testing.T) {
	stage, next := scheduledStage("s"), scheduledStage("n")
	p := stagePool{event: bson.M{"sourceId": "e"}, stages: []bson.M{stage, bson.M{}, next, scheduledStage("other")}, accepted: []string{"u"}, existing: []string{"v"}, scores: map[string]dto.EventLeaderboardState{}}
	ctx := t.Context()
	if n, err := p.notifyOutcomes(ctx, jobs.Outbox{}, stage, next, nil); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	stage["stageResultRevision"] = 1
	if n, err := p.notifyOutcomes(ctx, jobs.Outbox{}, stage, next, nil); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	if intent := p.outcomeNotice(stage, next, nil, false); intent.Tag != "event-stage-not-advanced-e-s" || intent.Payload["stageIndex"] != "1" {
		t.Fatal(intent)
	}
	stage["stageResultRevision"] = 2
	if intent := p.outcomeNotice(stage, next, nil, true); intent.Tag != "event-stage-advanced-e-s-r2" || intent.Payload["stageTotal"] != "3" || intent.Payload["stageIndex"] != "2" {
		t.Fatal(intent)
	}
	p.scores["s"] = dto.EventLeaderboardState{Groups: []rankingGroup{{Members: []rankingPlayer{{MemberID: "u"}, {MemberID: "v"}}}}}
	none, fail, ok := eventRows(), testdb.Failure(), testdb.Written(1)
	skip := eventRows(bson.M{"userId": "u", "blockedUserIds": bson.A{"scheduler"}}, bson.M{"userId": "v", "blockedUserIds": bson.A{"scheduler"}})
	for _, tc := range []struct {
		name  string
		ids   []string
		steps []bson.D
		want  int
	}{
		{"lookup", nil, []bson.D{fail}, -1}, {"published", nil, []bson.D{eventRows(bson.M{})}, 0},
		{"winner", []string{"u"}, []bson.D{none, fail}, -1}, {"others", nil, []bson.D{none, fail}, -1},
		{"all", []string{"u", "v"}, []bson.D{none, skip, none, ok}, 1}, {"split", []string{"u"}, []bson.D{none, skip, skip, none, ok}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			n, err := p.notifyOutcomes(ctx, jobs.Outbox{DB: db.DB, Routing: eventRouting(false)}, stage, next, tc.ids)
			if (err != nil) != (tc.want < 0) || err == nil && n != tc.want || len(db.Commands) != len(tc.steps) {
				t.Fatal(n, err, len(db.Commands))
			}
		})
	}
}
func TestScoreGroups(t *testing.T) {
	none, fail, ok := eventRows(), testdb.Failure(), testdb.Written(1)
	plan := gen.GroupPlan{Target: gen.GroupTarget{OwnerID: "g", GroupID: "group"}, Members: []string{"u"}}
	for i, steps := range [][]bson.D{{fail}, {none, fail}, {none, ok, fail}, {scheduledRoster("g", "u"), none, ok}, {none, ok, none, ok}} {
		db := testdb.Offline(t, steps...)
		n, err := reconcileScoreGroups(t.Context(), db.DB, nil, "s", []gen.GroupPlan{plan})
		if (err != nil) != (i < 3) || n != max(0, i-3) || len(db.Commands) != len(steps) {
			t.Fatal(i, n, err)
		}
	}
}

func TestSyncAdvancing(t *testing.T) {
	none, fail, ok := eventRows(), testdb.Failure(), testdb.Written(1)
	profiles := scheduledProfiles()
	for _, tc := range []struct {
		name string
		tail []bson.D
		want int
	}{
		{"events", nil, -1}, {"target", []bson.D{fail}, -1}, {"no groups", nil, 0}, {"no advancers", nil, 0}, {"incomplete", nil, -1},
		{"roster", []bson.D{fail}, -1}, {"parent", []bson.D{none, ok, none, ok, fail}, -1},
		{"outcome", []bson.D{scheduledRoster(groupOwner("e", "n", "n:group:1"), "u"), none, ok, fail}, -1},
		{"changed", []bson.D{none, ok, none, ok, none, none, none, eventRows(bson.M{})}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first, next := scheduledStage("s"), scheduledStage("n")
			first["stageStatus"] = "F"
			first["stageResultRevision"] = 1
			if tc.name != "incomplete" {
				next["tournamentGroupCapacityMin"] = 1
			}
			if tc.name == "no groups" || tc.name == "no advancers" {
				delete(next, "tournamentGroupCapacityMin")
				delete(next, "tournamentGroupCapacityMax")
			}
			if tc.name == "target" {
				next["id"] = "mingle-round-2"
			}
			event := scheduledEvent(bson.M{}, first, next)
			if tc.name == "target" {
				event["mode"] = "Mingle"
			}
			group := groupOwner("e", "s", "s:group:1")
			score := eventRows(bson.M{"groupId": "s:group:1", "memberId": "u", "entryType": "score", "scoreValue": 10})
			steps := []bson.D{eventRows(event), none, scheduledRoster("e", "u", "v")}
			if tc.name == "no advancers" {
				steps = append(steps, none, none)
			} else {
				steps = append(steps, eventRows(scheduledEvent(first)), none, score, none, scheduledRoster(group, "u", "v"), profiles)
			}
			steps = append(steps, none, none, profiles)
			if tc.name == "events" {
				steps = []bson.D{fail}
			}
			db := testdb.Offline(t, append(steps, tc.tail...)...)
			n, err := schedulerFixture("", "u", "v").syncAdvancing(t.Context(), jobs.Outbox{DB: db.DB, Routing: eventRouting(false)}, nil)
			if (err != nil) != (tc.want < 0) || err == nil && n != tc.want || len(db.Commands) != len(steps)+len(tc.tail) {
				t.Fatal(n, err, len(db.Commands), len(steps)+len(tc.tail))
			}
		})
	}
}
func TestMissingCampaignGraphUsesParticipants(t *testing.T) {
	event := scheduledEvent(bson.M{"id": "s"})
	event["campaignId"] = "missing"
	db := testdb.Offline(t, eventRows(event), eventRows(), scheduledRoster("e", "u", "v"), scheduledProfiles())
	batch, err := schedulerFixture("").loadStages(t.Context(), jobs.Outbox{DB: db.DB, Routing: eventRouting(false)}, nil, bson.M{}, tournamentGroupMode, roomRound{})
	if err != nil || len(batch.planners["missing"].Weights) != 2 {
		t.Fatal(err, batch)
	}
}

func TestWeeklyGameRooms(t *testing.T) {
	for _, tc := range []struct {
		name, rule, last string
		raw, want        bool
	}{
		{"new without an event", RandomRule, "", false, true},
		{"fail chat", RandomRule, "", false, false},
		{"fail notify", RandomRule, "", false, false},
		{"fail marker", RandomRule, "", false, false},
		{"matching", RandomRule, "", false, true},
		{"work", RandomRule, "", false, true},
		{"not new after meeting", RandomRule, "first", false, false},
		{"unprojected meeting", RandomRule, "", true, false},
		{"no repeat without history", MetRule, "", false, false},
		{"second chance", MetRule, "first", false, true},
		{"only met once", MetRule, "second", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t)
			published := false
			db.Respond = func(cmd string, body bson.M) bson.D {
				if cmd == "distinct" {
					return matchingIDs("myscoutee-community", "voting")
				}
				if cmd != "find" {
					return testdb.Written(1)
				}
				coll := body["find"].(string)
				filter := body["filter"].(bson.M)
				if published && (tc.name == "fail notify" && coll == "users" || tc.name == "fail marker" && coll == "schedulerPlanMarkers") {
					return testdb.Failure()
				}
				switch coll {
				case "users":
					if filter["profileStatus"] == "public" {
						if filter["workspaceGroupId"] == nil || filter["gameSettings.enabled"] == nil {
							t.Fatal(filter)
						}
						if tc.name == "matching" || tc.name == "work" {
							return eventRows(bson.M{"userId": "u", "workspaceGroupId": tc.name, "gender": "Man", "profileStatus": "public"}, bson.M{"userId": "v", "workspaceGroupId": tc.name, "gender": "Woman", "profileStatus": "public"})
						}
						return scheduledProfiles()
					}
					return testdb.Rows(coll, bson.M{"userId": "u", "blockedUserIds": bson.A{"scheduler"}}, bson.M{"userId": "v", "blockedUserIds": bson.A{"scheduler"}})
				case "events":
					if filter["syncKey"] == nil && filter["friendshipsProjected"] == nil {
						t.Fatalf("unexpected source event lookup: %v", filter)
					}
				case "userFriendships":
					if tc.last != "" {
						return testdb.Rows(coll, bson.M{"leftUserId": "u", "rightUserId": "v", "firstEventId": "first", "lastEventId": tc.last})
					}
				case "userRates":
					if tc.raw {
						return testdb.Rows(coll, bson.M{"ownerUserId": "v", "relatedUserId": "u"})
					}
				}
				return testdb.Rows(coll)
			}
			chats := 0
			sync := func(_ context.Context, a RoomAssignment, body, kind string) int {
				if kind != "random-room-welcome" || !slices.Equal(a.Members, []string{"u", "v"}) || a.Room["parentEventId"] != nil {
					t.Fatal(a, kind)
				}
				published = true
				if tc.name == "fail chat" {
					return 500
				}
				chats++
				return 200
			}
			run := &jobs.JobRun{Started: time.Date(2026, 12, 30, 3, 0, 0, 0, time.UTC), Config: &rules.NotificationRuleConfig{Parameters: []rules.ParameterField{
				{Key: "jobs.process.randomGroups.minRoomSize", NumberValue: new(2.)}, {Key: "jobs.process.randomGroups.maxRoomSize", NumberValue: new(2.)},
			}}}
			run.Key = tc.rule
			if tc.name == "matching" {
				run.Config.ScheduleSlots = []*rules.ScheduleSlot{{Frequency: "weekly", DayOfWeek: new(int32(3)), Time: "03:00", Timezone: "UTC"}}
			}
			if tc.name == "work" {
				run.Started = time.Time{}
			}
			n, u, err := schedulerFixture("", "u", "v").AssignRandomGroups(t.Context(), jobs.Outbox{DB: db.DB, Routing: eventRouting(false)}, run, sync)
			if tc.name == "fail chat" || tc.name == "fail marker" || tc.name == "fail notify" {
				if err == nil || !published {
					t.Fatal(tc.name, err)
				}
				return
			}
			if err != nil || chats != n || u != 2*n || (n == 1) != tc.want || n > 1 {
				t.Fatal(n, u, chats, err)
			}
		})
	}
}

func TestWeeklyWorkspaceRules(t *testing.T) {
	min := rules.ParameterField{Key: "jobs.process.randomGroups.minRoomSize", NumberValue: new(2.)}
	max := rules.ParameterField{Key: "jobs.process.randomGroups.maxRoomSize", NumberValue: new(2.)}
	run := &jobs.JobRun{Config: &rules.NotificationRuleConfig{}}
	run.Group = new("community")
	s := schedulerFixture("", "u", "v")
	if _, _, err := s.AssignRandomGroups(t.Context(), jobs.Outbox{}, run, nil); err != nil {
		t.Fatal(err)
	}
	run.Group = nil
	for _, fields := range [][]rules.ParameterField{{min}, {max}, {min, min}, {max, max}, {min, {Key: max.Key}}, {{Key: min.Key}, max}} {
		run.Config.Parameters = fields
		if _, _, err := s.AssignRandomGroups(t.Context(), jobs.Outbox{}, run, nil); err == nil {
			t.Fatal(fields)
		}
	}
	run.Config.Parameters = []rules.ParameterField{min, max}
	fail, none, spaces := testdb.Failure(), eventRows(), matchingIDs("voting")
	players := eventRows(bson.M{"userId": "u", "workspaceGroupId": "work", "gender": "Man", "profileStatus": "public"}, bson.M{"userId": "v", "workspaceGroupId": "matching", "gender": "Woman", "profileStatus": "public"})
	for _, steps := range [][]bson.D{{fail}, {spaces, fail}, {spaces, players, fail}, {spaces, players, none, fail}, {spaces, players, none, none, fail}, {spaces, players, none, none, none, fail}, {spaces, players, none, none, none, none, none}} {
		db := testdb.Offline(t, steps...)
		scheduler := s
		if len(steps) == 7 {
			scheduler = schedulerFixture("graph")
		}
		if _, _, err := scheduler.AssignRandomGroups(t.Context(), jobs.Outbox{DB: db.DB}, run, nil); err == nil {
			t.Fatal(steps)
		}
	}
	excluded := eventRows(bson.M{}, bson.M{"userId": "off", "profileStatus": "public", "gameSettings": bson.M{"enabled": false}}, bson.M{"userId": "blocked", "profileStatus": "public", "status": "B"})
	if n, _, err := s.AssignRandomGroups(t.Context(), jobs.Outbox{DB: testdb.Offline(t, spaces, excluded, none).DB}, run, nil); n != 0 || err != nil {
		t.Fatal(n, err)
	}
	occupied := map[string]bool{"wk:1": true}
	plans := weeklyPlans(algorithm.NewPlanner(&affinity.GraphSnapshot{Users: []string{"u", "v"}, Edges: []affinity.Edge{{Left: "u", Right: "v", Weight: 1}}}), []string{"u", "v"}, map[string]string{"u": "man", "v": "woman"}, 2, "wk:", occupied)
	if len(plans) != 1 || plans[0].Target.OwnerID != "wk:2" {
		t.Fatal(plans)
	}
	for _, marker := range []bson.D{none, eventRows(bson.M{"ownerId": "prior", "userIds": bson.A{"u"}})} {
		db := testdb.Offline(t, spaces, players, marker, none, none, none)
		n, u, err := s.AssignRandomGroups(t.Context(), jobs.Outbox{DB: db.DB}, run, nil)
		if err != nil || n != u || n > 1 || db.Commands[1].Lookup("filter", "workspaceGroupId", "$nin", "0").StringValue() != "voting" {
			t.Fatal(n, u, err)
		}
	}
}
