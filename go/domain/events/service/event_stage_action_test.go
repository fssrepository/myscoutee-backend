package service

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func stageRequest(action string) dto.EventStageActionRequest {
	return dto.EventStageActionRequest{Action: action, SourceID: "e", SubEventID: "s"}
}
func TestStageTransitionWindows(t *testing.T) {
	const before = "2026-01-01T10:00:00Z"
	const after = "2026-01-01T12:00:00Z"
	now := time.Date(2026, 1, 1, 11, 0, 0, 0, time.UTC).UnixMilli()
	for _, tc := range []struct {
		action, from, start, end string
		ok                       bool
		status                   string
	}{
		{"start-tournament", "E", "", "", true, "A"}, {"start-tournament", "A", "", "", false, "A"}, {"start-tournament", "RS", "", "", false, "A"}, {"start-tournament", "RS", before, "", true, "A"},
		{"close-stage", "E", "", "", true, "SR"}, {"close-stage", "A", "", "", false, "SR"}, {"close-stage", "RS", "", before, true, "SR"}, {"close-stage", "S", "", "", false, "SR"},
		{"finalize-stage", "SR", "", "", true, "F"}, {"reopen-scores", "F", "", "", true, "SR"}, {"reopen-scores", "SR", "", "", false, "SR"},
		{"suspend-tournament", "S", "", "", false, "S"}, {"suspend-tournament", "A", "", "", false, "S"}, {"suspend-tournament", "A", after, after, false, "S"}, {"suspend-tournament", "A", before, after, true, "S"},
		{"resume-tournament", "S", "", "", true, "A"}, {"resume-tournament", "S", "", after, true, "A"}, {"resume-tournament", "S", "", before, true, "SR"},
	} {
		target := stageActionTarget(stageRequest(tc.action))
		items := bson.A{bson.M{"stageStatus": tc.from, "startAt": tc.start, "endAt": tc.end}}
		if target.allowed(items, 0, now) != tc.ok || target.status != tc.status {
			t.Fatal(tc, target)
		}
	}
	target := stageTarget{}
	if target.allowed(nil, -1, now) || target.allowed(nil, 0, now) || target.allowed(bson.A{"bad"}, 0, now) || target.allowed(bson.A{bson.M{}}, 0, now) {
		t.Fatal("invalid stage")
	}
	for _, tc := range []struct {
		state, updated, final string
		allowed               bool
	}{
		{"RS", "now", "now", true}, {"A", "", "", true}, {"S", "", "", false}, {"A", "now", "", false}, {"A", "", "now", false},
	} {
		stage := scheduledStage("s")
		stage["stageStatus"] = tc.state
		stage["stageStatusUpdatedAt"] = tc.updated
		stage["stageFinalizedAt"] = tc.final
		if canReopenScores(bson.A{nil, bson.M{}, bson.M{"tournamentGroupCapacityMin": 2}, stage}, 0) != tc.allowed {
			t.Fatal(tc)
		}
	}
	if !canReopenScores(bson.A{nil, bson.M{"tournamentGroupCapacityMin": 1, "capacityMax": 1}}, 0) {
		t.Fatal("unstarted")
	}
	stage := bson.M{"stageStatus": "F"}
	final := stageActionTarget(stageRequest("finalize-stage"))
	final.apply(stage, "a", "now")
	if stage["stageResultRevision"] != 1 {
		t.Fatal(stage)
	}
	reopen := stageActionTarget(stageRequest("reopen-scores"))
	reopen.apply(stage, "a", "then")
	final.apply(stage, "b", "today")
	if stage["stageResultRevision"] != 2 || stage["stageFinalizedByUserId"] != "b" {
		t.Fatal(stage)
	}
}
func TestPrepareStageChange(t *testing.T) {
	ctx := t.Context()
	none, fail := eventRows(), testdb.Failure()
	user := bson.M{"userId": "u"}
	if change, code := PrepareStageAction(ctx, nil, user, dto.EventStageActionRequest{}); code != 200 || change != nil || change.Result() != nil {
		t.Fatal(change, code)
	}
	if change, code := PrepareStageAction(ctx, nil, user, stageRequest("bad")); code != 200 || change != nil {
		t.Fatal(change, code)
	}
	admin := eventRows(lifecycleAction("A").Event)
	parent := eventRows(scheduledEvent(scheduledStage("s")))
	initial := func(steps ...bson.D) []bson.D {
		return lifecycleAllowed(append([]bson.D{admin, none, none}, steps...)...)
	}
	runtime := eventRows(bson.M{}, bson.M{"ownerId": "e"}, bson.M{"ownerId": "e", "subEventId": "unused"}, bson.M{"ownerId": "e", "subEventId": "s", "stageStatus": "SR"})
	for _, tc := range []struct {
		name   string
		steps  []bson.D
		status int
		found  bool
	}{
		{"permission", []bson.D{fail}, 503, false}, {"forbidden", eventPermission(false), 403, false},
		{"event", lifecycleAllowed(fail), 503, false}, {"missing", lifecycleAllowed(none), 200, false}, {"non admin", lifecycleAllowed(parent, none, none), 200, false},
		{"gone", initial(none), 200, false}, {"parent", initial(fail), 503, false}, {"definitions", initial(eventRows(bson.M{"subEventDefinitions": bson.A{"bad"}})), 503, false},
		{"stage", initial(admin), 200, false}, {"index", initial(eventRows(scheduledEvent("bad"))), 200, false}, {"runtime", initial(parent, fail), 503, false},
		{"allowed", initial(parent, runtime), 200, true}, {"slot", initial(parent, eventRows(bson.M{"parentEventId": "e", "subEvents": bson.A{scheduledStage("s")}}), none), 200, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			q := stageRequest("finalize-stage")
			if tc.name == "slot" {
				q.SlotSourceID = "slot"
			}
			if tc.name == "index" {
				q.SubEventIndex = new(0)
			}
			c, code := PrepareStageAction(ctx, db.DB, user, q)
			if code != tc.status || (c != nil) != tc.found || len(db.Commands) != len(tc.steps) {
				t.Fatal(c, code, len(db.Commands))
			}
			if c != nil && (c.Allowed != (tc.name == "allowed") || c.Generated != (tc.name == "slot") || c.Result()["action"] != "finalize-stage") {
				t.Fatal(c)
			}
		})
	}
	db := testdb.Offline(t, runtime)
	if _, err := loadStageRuntimes(ctx, invalidEventDB(db, 0), []string{"e"}); err == nil {
		t.Fatal("invalid runtime")
	}
	if resolveStageIndex(bson.A{nil}, "", new(-1)) != -1 || resolveStageIndex(bson.A{nil}, "", new(1)) != -1 {
		t.Fatal("index")
	}
}
func TestStageSlots(t *testing.T) {
	ctx := t.Context()
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	none, fail := eventRows(), testdb.Failure()
	const slot = "e:slot:am:2027-01-01T09:00:00Z"
	parent := bson.M{"sourceId": "e", "slotsEnabled": true, "startAtIso": "2027-01-01T08:00:00Z", "endAtIso": "2027-01-02T21:00:00Z", "frequency": "daily", "subEventsEnabled": true, "subEventDefinitions": bson.A{bson.M{"id": "s", "durationMinutes": 45}}, "slotTemplates": bson.A{bson.M{"id": "am", "startAt": "2027-01-01T09:00:00Z"}}}
	for _, tc := range []struct {
		name, slot string
		event      bson.M
		steps      []bson.D
		want       int
	}{
		{"find", slot, nil, []bson.D{fail}, -1}, {"cursor", slot, nil, []bson.D{eventCursor(), fail, testdb.Written(1)}, -1}, {"decode", slot, nil, []bson.D{eventRows(bson.M{})}, -1},
		{"other", slot, nil, []bson.D{eventRows(bson.M{}, bson.M{"parentEventId": "other"})}, 0},
		{"workspace", slot, nil, []bson.D{eventRows(bson.M{"parentEventId": "e", "workspaceGroupId": "different"})}, 0},
		{"bad slot", slot, nil, []bson.D{eventRows(bson.M{"parentEventId": "e", "subEventDefinitions": bson.A{"invalid"}})}, -1},
		{"bad parent", slot, bson.M{"subEventDefinitions": bson.A{"bad"}}, []bson.D{none}, -1},
		{"stored", slot, nil, []bson.D{eventRows(bson.M{"sourceId": slot, "parentEventId": "e", "startAtIso": "2027-01-01T09:00:00Z", "endAtIso": "2027-01-01T10:00:00Z"})}, 1},
		{"past", "other", parent, []bson.D{eventRows(bson.M{"parentEventId": "e", "endAtIso": "2020-01-01T10:00:00Z"})}, 0},
		{"template", slot, parent, []bson.D{none}, 1}, {"unknown", "e:slot:unknown", parent, []bson.D{none}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			database := db.DB
			if tc.name == "decode" {
				database = invalidEventDB(db, 0)
			}
			items, err := (&EventAction{ID: "e", Event: tc.event}).stageSlot(ctx, database, tc.slot, now)
			if (err != nil) != (tc.want < 0) || err == nil && len(items) != tc.want {
				t.Fatal(items, err)
			}
		})
	}
}
func TestTournamentWinners(t *testing.T) {
	state := dto.EventLeaderboardState{}
	if ids, chat := finalWinners(state); len(ids) != 0 || !strings.Contains(chat, "Results are ready") {
		t.Fatal(ids, chat)
	}
	state.Groups = []rankingGroup{{Members: []rankingPlayer{{MemberID: "a", MemberName: "Alice"}}, ScoreRows: []scoreStanding{{MemberID: "a", ParticipantState: "A"}, {MemberID: "other", ParticipantState: "A"}}}}
	if ids, chat := finalWinners(state); !slices.Equal(ids, []string{"a"}) || !strings.Contains(chat, "Alice") {
		t.Fatal(ids, chat)
	}
	state.Groups = append(state.Groups, rankingGroup{FifaRows: []fifaStanding{{MemberID: "d", ParticipantState: "DQ"}, {MemberID: "b", ParticipantState: "A"}}})
	if ids, chat := finalWinners(state); !slices.Equal(ids, []string{"a", "b"}) || !strings.Contains(chat, "Alice, b") {
		t.Fatal(ids, chat)
	}
	state.Groups = append(state.Groups, rankingGroup{AdvancingMemberIDs: []string{"c", "e", "a"}})
	if ids, chat := finalWinners(state); len(ids) != 4 || !strings.Contains(chat, "and 1 more") {
		t.Fatal(ids, chat)
	}
}

func stageChange(action string, generated bool) *StageChange {
	return &StageChange{Parent: lifecycleAction("A"), Owner: "e", Items: bson.A{scheduledStage("s")}, Allowed: true, Generated: generated, Target: *stageActionTarget(stageRequest(action)), Now: "2027-01-01T10:00:00Z"}
}
func TestStageGroupsAndPayload(t *testing.T) {
	a, b := scheduledStage("a"), scheduledStage("b")
	a["capacityMax"] = 0
	optional := scheduledStage("optional")
	optional["optional"] = true
	event := scheduledEvent(nil, optional, bson.M{"tournamentGroupCapacityMin": 1}, scheduledStage(""), a, b, scheduledStage("c"))
	b["stageResultRevision"] = 3
	payload, err := stagePayload(event, b)
	if err != nil || payload["stageIndex"] != "3" || payload["stageTotal"] != "4" || payload["stageResultRevision"] != "3" {
		t.Fatal(payload, err)
	}
	if count, err := stageGroupCount(event, bson.M{}); count != 0 || err != nil {
		t.Fatal(count, err)
	}
	if n := totalGroupCount("s", 2, []string{"s:group:1", "s:group:01", "s:group:0", "s:group:X", "s:group:3", "manual", "manual"}); n != 7 {
		t.Fatal(n)
	}
	stageRuntimes{"e": {"a": {"stageResultRevision": 3}}}.apply("e", bson.A{nil, a})
	if a["stageResultRevision"] != 3 {
		t.Fatal(a)
	}
}
func TestSaveStageAction(t *testing.T) {
	ctx := t.Context()
	none, fail, ok := eventRows(), testdb.Failure(), testdb.Written(1)
	current := eventRows(bson.M{"_id": "runtime"})
	row := bson.M{"_id": "id", "subEvents": bson.A{scheduledStage("s")}}
	saved := eventRows(row)
	invalid := bson.M{"subEventDefinitions": bson.A{"bad"}}
	for _, tc := range []struct {
		name, action string
		generated    bool
		steps        []bson.D
		status       int
	}{
		{"noop", "close-stage", false, nil, 200}, {"empty", "close-stage", true, nil, 200}, {"invalid", "close-stage", true, nil, 503},
		{"lookup", "close-stage", true, []bson.D{fail}, 503}, {"distinct", "close-stage", true, []bson.D{current, fail}, 503},
		{"enqueue", "close-stage", true, []bson.D{none, ok}, 503}, {"generated", "close-stage", true, []bson.D{current, eventDistinct("manual"), ok}, 200},
		{"insert", "close-stage", true, []bson.D{none, fail}, 503}, {"duplicate", "close-stage", true, []bson.D{none, testdb.DuplicateKey()}, 409},
		{"update", "close-stage", true, []bson.D{current, eventDistinct(), fail}, 503}, {"conflict", "close-stage", true, []bson.D{current, eventDistinct(), testdb.Written(0)}, 409},
		{"generated start", "start-tournament", true, []bson.D{none, ok, saved, ok, saved}, 200},
		{"persist", "start-tournament", false, []bson.D{fail}, 503}, {"reload", "close-stage", false, []bson.D{saved, ok, fail}, 503},
		{"reminders", "close-stage", false, []bson.D{saved, ok, saved}, 503}, {"stored", "start-tournament", false, []bson.D{eventRows(bson.M{}, bson.M{"subEvents": bson.A{nil}}, row), ok, saved, none, ok}, 200},
		{"later", "start-tournament", false, []bson.D{eventRows(bson.M{"_id": "id", "subEvents": bson.A{nil, scheduledStage("s")}}), ok, eventRows(bson.M{"subEvents": bson.A{nil}}), none, ok}, 200},
		{"missing", "close-stage", false, []bson.D{saved, ok, eventRows(bson.M{}), none, ok}, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			c := stageChange(tc.action, tc.generated)
			switch tc.name {
			case "noop":
				c.Allowed = false
			case "empty":
				c.Items[0] = bson.M{}
			case "invalid":
				c.Parent.Event = invalid
			case "generated start":
				c.Owner = "slot"
			case "later":
				c.Items = append(bson.A{nil}, c.Items...)
				c.Index = 1
			}
			if code := c.Save(ctx, db.DB, eventWork(tc.name)); code != tc.status || len(db.Commands) != len(tc.steps) {
				t.Fatal(code, len(db.Commands))
			}
			if tc.action == "start-tournament" && c.Result()["autoInviter"] != false {
				t.Fatal(c.Result())
			}
			if tc.name == "stored" && db.Commands[1].Lookup("updates", "0", "u", "$set", "visibility").StringValue() != "Invitation only" {
				t.Fatal(db.Commands)
			}
		})
	}
}
func TestStageDelivery(t *testing.T) {
	ctx := t.Context()
	none, fail := eventRows(), testdb.Failure()
	board := []bson.D{eventRows(scheduledEvent(scheduledStage("s"))), none, eventRows(bson.M{"groupId": "s:group:1", "entryType": "score", "memberId": "u", "scoreValue": 10}), none, scheduledRoster(groupOwner("e", "s", "s:group:1"), "u", "v"), scheduledProfiles()}
	for _, tc := range []struct {
		name, action, owner string
		steps               []bson.D
		messages            int
	}{
		{"noop", "close-stage", "e", nil, 0}, {"resume", "resume-tournament", "e", nil, 2}, {"active", "resume-tournament", "e", nil, 0}, {"closed", "close-stage", "e", nil, 2},
		{"slot closed", "close-stage", "slot", []bson.D{none}, 1}, {"roster", "suspend-tournament", "slot", []bson.D{fail}, -1}, {"suspended", "suspend-tournament", "slot", []bson.D{scheduledRoster("slot", "v")}, 1},
		{"payload", "start-tournament", "e", nil, -1}, {"leaderboard", "start-tournament", "e", []bson.D{fail}, -1},
		{"start", "start-tournament", "slot", []bson.D{none, none, scheduledRoster("slot", "v")}, 1}, {"participants", "start-tournament", "slot", []bson.D{none, none, fail}, -1},
		{"reopened", "reopen-scores", "e", []bson.D{none, none}, 1}, {"empty", "start-tournament", "e", []bson.D{none, none}, 0},
		{"next", "finalize-stage", "e", []bson.D{none, none}, 1}, {"final", "finalize-stage", "e", []bson.D{none, none}, 1}, {"winners", "finalize-stage", "e", board, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			c := stageChange(tc.action, false)
			c.Owner = tc.owner
			switch tc.name {
			case "noop":
				c.Allowed = false
			case "active":
				c.Target.status = "A"
			case "payload":
				c.Parent.Event = bson.M{"subEventDefinitions": bson.A{"bad"}}
			case "empty":
				c.Parent.Before = nil
			case "next":
				c.Items = append(c.Items, scheduledStage("next"))
			}
			d, err := c.Delivery(ctx, db.DB, nil)
			if (err != nil) != (tc.messages < 0) || err == nil && len(d.Messages) != tc.messages || len(db.Commands) != len(tc.steps) {
				t.Fatal(len(d.Messages), err, d.Chat, len(db.Commands))
			}
			if tc.messages > 0 {
				out := &eventDelivery{}
				if d.Chat == "" || d.Notify(ctx, out) != nil || len(out.intents) != tc.messages || d.Notify(ctx, &eventDelivery{fail: true}) == nil {
					t.Fatal(d)
				}
			}
		})
	}
}
