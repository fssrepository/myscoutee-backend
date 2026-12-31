package service

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	affinity "github.com/fssrepository/myscoutee-backend/go/domain/affinity/api"
	"github.com/fssrepository/myscoutee-backend/go/domain/events/algorithm/gen"
	"github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func mingleMembers(ids ...string) bson.D {
	var rows []bson.M
	for _, id := range ids {
		rows = append(rows, bson.M{"userId": id, "role": "Member", "status": "accepted"})
	}
	return eventRows(rows...)
}
func mingleFixture() bson.M {
	return bson.M{"sourceId": "e", "workspaceGroupId": "space", "mingleConfiguration": bson.M{"groupSize": 2, "requireGenderBalance": false}}
}
func TestMingleRecords(t *testing.T) {
	ctx := t.Context()
	if mingleSub(-1) != "" || mingleGroup("", 1, 1) != "" || mingleGroup("e", 0, 1) != "" || mingleGroup("e", 1, 0) != "" || mingleGroup("e", 1, 2) != "e:mingle-round-1:table:2" {
		t.Fatal("keys")
	}
	if r, err := mingleEvent(ctx, nil, ""); err != nil || r != nil {
		t.Fatal(r, err)
	}
	db := testdb.Offline(t, eventRows(bson.M{"ownerUserId": "other", "status": "D"}, bson.M{"status": "A"}, bson.M{"updatedDate": "2", "status": "A"}, bson.M{"status": "A", "updatedDate": "1"}, bson.M{"status": "D"}))
	if r, err := mingleEvent(ctx, db.DB, "e"); err != nil || r["updatedDate"] != "2" {
		t.Fatal(r, err)
	}
	ok := testdb.Written(1)
	db = testdb.Offline(t, ok, ok)
	if err := EnsureMingleIndexes(ctx, db.DB); err != nil || !db.Commands[0].Lookup("indexes", "0", "unique").Boolean() || db.Commands[1].Lookup("indexes", "1", "name").StringValue() != "mingle_round_event_number" {
		t.Fatal(err)
	}
	if EnsureMingleIndexes(ctx, testdb.Offline(t, testdb.Failure()).DB) == nil {
		t.Fatal("index failure")
	}
}
func TestQueryMingleViews(t *testing.T) {
	ctx := t.Context()
	user := bson.M{"userId": "u", "workspaceGroupId": "space"}
	session := bson.M{"eventId": "e", "currentRoundNumber": 2, "phaseStartedAtIso": "start", "status": "ROUND"}
	sessions, event, none, fail := eventRows(session), eventRows(mingleFixture()), eventRows(), testdb.Failure()
	manager := eventRows(bson.M{"creatorUserId": "u", "workspaceGroupId": "space"})
	member := mingleMembers("u")
	history := eventRows(bson.M{"roundNumber": 1, "status": "COMPLETED", "tables": bson.A{"bad", bson.M{"tableNumber": 1, "memberUserIds": bson.A{"other"}}, bson.M{"tableNumber": 2, "memberUserIds": bson.A{"u", "v"}}, bson.M{"tableNumber": 3, "memberUserIds": bson.A{"u"}}}})
	live := eventRows(bson.M{"eventId": "e", "roundNumber": 2, "tables": bson.A{bson.M{"tableNumber": 1}}})
	roster := eventRows(bson.M{"ownerId": mingleGroup("e", 2, 1), "userId": "v", "status": "accepted"})
	profiles := eventRows(bson.M{"userId": "u", "name": "First Last", "images": bson.A{"pic"}})
	for _, tc := range []struct {
		name    string
		replies []bson.D
		status  int
	}{
		{"find", []bson.D{fail}, 503}, {"cursor", []bson.D{eventCursor(), fail, testdb.Written(1)}, 503}, {"decode", []bson.D{sessions}, 503}, {"event", []bson.D{sessions, fail}, 503},
		{"hidden", []bson.D{eventRows(session, session, session), none, eventRows(bson.M{}), event, none, none, none, none}, 0},
		{"access", []bson.D{sessions, event, fail}, 503}, {"snapshot", []bson.D{sessions, event, none, none, fail}, 503},
		{"configuration", []bson.D{sessions, manager, none, manager, none, none}, 409},
		{"round", []bson.D{sessions, event, none, manager, none, none, fail}, 503},
		{"roster", []bson.D{sessions, event, none, manager, none, none, live, fail}, 503},
		{"profiles", []bson.D{sessions, event, none, none, none, member, history, fail}, 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.replies...)
			database := db.DB
			if tc.name == "decode" {
				database = invalidEventDB(db, 0)
			}
			state, f := QueryMingle(ctx, database, user, "", 1)
			if state != nil || (f != nil) != (tc.status != 0) || f != nil && f.Status != tc.status {
				t.Fatal(state, f, db.Commands)
			}
		})
	}
	db := testdb.Offline(t, sessions, event, none, none, none, member, history, profiles)
	state, f := QueryMingle(ctx, db.DB, user, "e", 1)
	if f != nil || state == nil || state.RoundNumber != 1 || state.CanManage || len(state.Tables) != 1 || *state.TableNumber != 2 || state.PhaseStartedAtISO == nil || state.PhaseEndsAtISO != nil {
		t.Fatal(state, f)
	}
	people := state.Tables[0].Participants
	if len(people) != 2 || *people[0].AvatarURL != "pic" || people[1].Name != "v" {
		t.Fatal(people)
	}
	db = testdb.Offline(t, sessions, event, none, manager, none, none, history, profiles)
	if state, f = QueryMingle(ctx, db.DB, user, "e", 1); f != nil || !state.CanManage || len(state.Tables) != 3 {
		t.Fatal(state, f)
	}
	db = testdb.Offline(t, sessions, event, none, none, none, member, live, roster)
	if state, f = QueryMingle(ctx, db.DB, user, "", 0); f != nil || !state.WaitingForTable || len(state.Tables) != 0 {
		t.Fatal(state, f)
	}
}
func TestApplyMingle(t *testing.T) {
	none, fail, event := eventRows(), testdb.Failure(), eventRows(mingleFixture())
	manager := eventRows(bson.M{"creatorUserId": "u", "workspaceGroupId": "space"})
	user := bson.M{"userId": "u", "workspaceGroupId": "space"}
	for _, tc := range []struct {
		status  int
		replies []bson.D
	}{
		{503, []bson.D{fail}}, {404, []bson.D{none}}, {404, []bson.D{eventRows(bson.M{})}}, {503, []bson.D{event, fail}}, {403, []bson.D{event, none, none}}, {503, []bson.D{event, none, manager, fail}},
		{200, []bson.D{event, none, manager, eventRows(bson.M{"eventId": "e", "status": "ROUND"}), none, manager, none, none, none}},
	} {
		db := testdb.Offline(t, tc.replies...)
		state, f := (EventScheduler{}).ApplyMingle(t.Context(), db.DB, user, nil, dto.MingleActionRequest{EventID: new("e"), Action: new(" Start ")})
		if tc.status == 200 {
			if f != nil || state == nil || !state.CanManage || state.Status != "ROUND" {
				t.Fatal(state, f)
			}
		} else if f == nil || f.Status != tc.status {
			t.Fatal(tc.status, f)
		}
	}
}
func TestPlanMingle(t *testing.T) {
	event := mingleFixture()
	none, fail, pair := eventRows(), testdb.Failure(), mingleMembers("u", "v")
	community := eventRows(bson.M{})
	blocked := eventRows(bson.M{"userId": "u", "blockedUserIds": bson.A{"v"}})
	history := eventRows(bson.M{"tables": bson.A{bson.M{"memberUserIds": bson.A{"u", "w"}}}})
	for _, tc := range []struct {
		name    string
		replies []bson.D
		code    string
	}{
		{"snapshot", []bson.D{fail}, "MINGLE_ACTION_FAILED"}, {"alone", []bson.D{none, mingleMembers("u")}, "MINGLE_MEMBERS_INSUFFICIENT"},
		{"priority", []bson.D{none, pair, fail}, "MINGLE_ACTION_FAILED"}, {"graph", []bson.D{none, pair, none}, "MINGLE_ACTION_FAILED"},
		{"profiles", []bson.D{none, pair, none, fail}, "MINGLE_ACTION_FAILED"}, {"history", []bson.D{none, pair, community, none, fail}, "MINGLE_ACTION_FAILED"},
		{"blocked", []bson.D{none, pair, community, blocked, none}, "MINGLE_TABLE_ASSIGNMENT_UNAVAILABLE"},
		{"balance", []bson.D{none, pair, community, none, none}, "MINGLE_TABLE_ASSIGNMENT_UNAVAILABLE_GENDER_BALANCE"},
		{"assigned", []bson.D{none, pair, none, none, history}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := EventScheduler{Graph: func(context.Context, *mongo.Database, []string) (*affinity.GraphSnapshot, error) {
				if tc.name == "graph" {
					return nil, errors.New("graph")
				}
				return &affinity.GraphSnapshot{}, nil
			}}
			db := testdb.Offline(t, tc.replies...)
			plan, f := s.planMingle(t.Context(), db.DB, event, bson.M{"groupSize": 2, "requireGenderBalance": tc.name == "balance"}, 2)
			if tc.code != "" {
				if f == nil || f.Code != tc.code {
					t.Fatal(plan, f)
				}
				return
			}
			if f != nil || len(plan.Tables) != 1 || !slices.Equal(plan.Tables[0].Members, []string{"u", "v"}) {
				t.Fatal(plan, f)
			}
		})
	}
}
func TestMingleNotification(t *testing.T) {
	ctx := t.Context()
	p := mingleAssignment{Members: []string{"u", "v", "w"}, Tables: []gen.MingleTable{{Number: 1, Members: []string{"u", "v"}}}}
	d := new(eventDelivery)
	if f := p.notify(ctx, d, mingleFixture(), "u", 2); f != nil || len(d.intents) != 2 || d.intents[0].Payload["tableNumber"] != "1" || !slices.Equal(d.intents[0].RecipientUserIDs, []string{"v"}) || d.intents[1].Type != "mingle-table-waiting" || d.intents[1].RecipientUserIDs[0] != "w" {
		t.Fatal(f, d)
	}
	d.fail = true
	if p.notify(ctx, d, nil, "u", 2) == nil {
		t.Fatal("table")
	}
	p.Tables[0].Members = []string{"u"}
	if p.notify(ctx, d, nil, "u", 2) == nil {
		t.Fatal("waiting")
	}
	if mingleSeconds(bson.M{"phaseEndsAtIso": "2026-01-01T00:00:15Z"}, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)) != 15 {
		t.Fatal("countdown")
	}
}

func TestMingleChanges(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	none, fail, ok := eventRows(), testdb.Failure(), testdb.Written(1)
	event := mingleFixture()
	stage := func(status string, n int, from, end string) bson.D {
		return eventRows(bson.M{"eventId": "e", "_id": "s", "documentVersion": int64(2), "revision": 3, "status": status, "currentRoundNumber": n, "pausedFromStatus": from, "pausedRemainingSeconds": 8, "phaseEndsAtIso": end})
	}
	round := stage("ROUND", 1, "", "2026-01-01T00:00:15Z")
	past := stage("ROUND", 1, "", "2025-01-01T00:00:00Z")
	paused := stage("PAUSED", 1, "ROUND", "")
	rest := stage("PAUSED", 1, "BREAK", "")
	done := stage("COMPLETED", 4, "", "")
	running := stage("BREAK", 2, "", "")
	finished := eventRows(bson.M{"eventId": "e", "roundNumber": 1, "tables": bson.A{bson.M{"tableNumber": 1}}})
	const storage = "MINGLE_ACTION_FAILED"
	for _, tc := range []struct {
		name, action string
		session      bson.D
		writes       []bson.D
		want         string
	}{
		{"unsupported", "unknown", none, nil, "MINGLE_ACTION_UNSUPPORTED"},
		{"not started", "next", none, nil, "MINGLE_SESSION_NOT_STARTED"},
		{"stale", "next", round, nil, "MINGLE_STATE_CHANGED"},
		{"already started", "start", round, nil, "ROUND"},
		{"already paused", "start", paused, nil, "PAUSED"},
		{"pause again", "pause", paused, nil, "PAUSED"},
		{"pause", "pause", round, []bson.D{ok}, "PAUSED"},
		{"resume again", "resume", running, nil, "BREAK"},
		{"resume", "resume", paused, []bson.D{ok}, "ROUND"},
		{"resume break", "resume", rest, []bson.D{ok}, "BREAK"},
		{"conflict", "pause", round, []bson.D{testdb.Written(0)}, "MINGLE_STATE_CHANGED"},
		{"write", "resume", paused, []bson.D{fail}, storage},
		{"missing config", "start", none, nil, "MINGLE_CONFIGURATION_REQUIRED"},
		{"paused next", "next", paused, nil, "MINGLE_STATE_CANNOT_ADVANCE"},
		{"restart", "next", done, nil, "MINGLE_ROUND_LIMIT_REACHED"},
		{"already done", "complete", done, nil, "COMPLETED"},
		{"finish error", "stop", paused, []bson.D{fail}, storage},
		{"finish round", "stop", paused, []bson.D{none, ok}, "COMPLETED"},
		{"finish break", "complete", rest, []bson.D{ok}, "COMPLETED"},
		{"stop between rounds", "stop", running, []bson.D{ok}, "COMPLETED"},
		{"last round", "advance", stage("ROUND", 4, "", ""), []bson.D{none, ok}, "COMPLETED"},
		{"close error", "next", round, []bson.D{fail}, storage},
		{"live roster", "next", round, []bson.D{finished, fail}, storage},
		{"break", "next", round, []bson.D{finished, none, ok, ok}, "BREAK"},
		{"auto idle", "advance", paused, nil, "PAUSED"},
		{"auto invalid deadline", "advance", running, nil, "BREAK"},
		{"auto early", "advance", round, nil, "ROUND"},
		{"auto deleted", "advance", past, []bson.D{none, ok}, "COMPLETED"},
		{"auto break", "advance", past, []bson.D{none, ok}, "BREAK"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, append([]bson.D{tc.session}, tc.writes...)...)
			var expected *int32
			if tc.name == "stale" {
				expected = new(int32(1))
			}
			e := event
			if tc.name == "missing config" || tc.name == "auto deleted" {
				e = nil
			}
			state, f := (EventScheduler{}).changeMingle(t.Context(), db.DB, nil, e, "e", "u", tc.action, expected, now, strings.HasPrefix(tc.name, "auto"))
			if len(db.Commands) != 1+len(tc.writes) {
				t.Fatal(db.Commands)
			}
			if f != nil {
				if f.Code != tc.want {
					t.Fatal(f)
				}
				return
			}
			if state["status"] != tc.want {
				t.Fatal(state, tc.want)
			}
			if len(tc.writes) > 0 && (state["documentVersion"] != int64(3) || state["revision"] != 4) {
				t.Fatal(state)
			}
			if tc.name == "pause" && state["pausedRemainingSeconds"] != int64(15) {
				t.Fatal(state)
			}
			if tc.name == "resume" && mingleSeconds(state, now) != 8 {
				t.Fatal(state)
			}
			if len(tc.writes) > 0 && tc.want == "COMPLETED" && (state["phaseEndsAtIso"] != nil || state["encountersPublished"] != false) {
				t.Fatal(state)
			}
		})
	}
}
func TestStartMingle(t *testing.T) {
	none, fail, ok, dup := eventRows(), testdb.Failure(), testdb.Written(1), testdb.DuplicateKey()
	for _, tc := range []struct {
		name   string
		steps  []bson.D
		status int
	}{
		{"plan", []bson.D{fail}, 503}, {"insert", []bson.D{dup}, 409}, {"roster", []bson.D{ok, fail}, 503}, {"members", []bson.D{ok, none, fail}, 503},
		{"session", []bson.D{ok, none, testdb.Written(2), dup}, 409}, {"delivery", []bson.D{ok, none, testdb.Written(2), ok}, 503}, {"start", []bson.D{ok, none, testdb.Written(2), ok}, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			replies := []bson.D{none}
			if tc.name != "plan" {
				replies = append(replies, none, mingleMembers("u", "v"), eventRows(bson.M{}), none, none)
			}
			db := testdb.Offline(t, append(replies, tc.steps...)...)
			d := &eventDelivery{fail: tc.name == "delivery"}
			state, f := (EventScheduler{}).changeMingle(t.Context(), db.DB, d, mingleFixture(), "e", "u", "start", new(int32(0)), time.Now(), false)
			if tc.status != 200 {
				if f == nil || f.Status != tc.status {
					t.Fatal(f, state)
				}
				return
			}
			if f != nil || state["status"] != "ROUND" || state["currentRoundNumber"] != 1 || state["revision"] != 1 || len(d.intents) != 1 {
				t.Fatal(f, state, d)
			}
		})
	}
}
