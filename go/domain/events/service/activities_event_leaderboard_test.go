package service

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func tournamentWork(fail bool, calls *[]string) EventLifecycleWork {
	return EventLifecycleWork{Enqueue: func(_ context.Context, _ *mongo.Database, id, actor string) error {
		*calls = append(*calls, id+":"+actor)
		if fail {
			return errors.New("enqueue")
		}
		return nil
	}}
}
func TestTournamentGroupsAndSlots(t *testing.T) {
	ctx := t.Context()
	none, fail := eventRows(), testdb.Failure()
	if e, err := tournamentEvent(ctx, nil, ""); e != nil || err != nil {
		t.Fatal(e, err)
	}
	if _, err := TournamentGroups(ctx, testdb.Offline(t, none, fail).DB, "e", "u", "u"); err == nil {
		t.Fatal("lookup")
	}
	m := mingleFixture()
	m["mode"] = "Mingle"
	if g, err := generatedGroups(ctx, testdb.Offline(t, none).DB, m, bson.M{"id": "mingle-round-1"}); err != nil || len(g) != 0 {
		t.Fatal(g, err)
	}
	if stages := tournamentStages(m); len(stages) != 1 || stages[0].(bson.M)["id"] != "mingle-round-1" {
		t.Fatal(stages)
	}
	for _, id := range []string{"unknown", "mingle-round-0"} {
		if g, err := generatedGroups(ctx, nil, m, bson.M{"id": id}); err != nil || len(g) != 0 {
			t.Fatal(g, err)
		}
	}
	db := testdb.Offline(t, eventRows(bson.M{"tables": bson.A{bson.M{"tableNumber": 3}, "bad", bson.M{"tableNumber": 1, "memberUserIds": bson.A{"v"}}}}))
	if g, err := generatedGroups(ctx, db.DB, m, bson.M{"id": "mingle-round-1"}); err != nil || len(g) != 2 || g[0].CapacityMin != 1 || g[1].Name != "Table 3" {
		t.Fatal(g, err)
	}
	if _, err := resolveGroups(ctx, testdb.Offline(t, fail).DB, "e", "s", m, bson.M{"id": "mingle-round-1"}); err == nil {
		t.Fatal("round")
	}
	stage := scheduledStage("s")
	event := eventRows(scheduledEvent(stage))
	defs := eventRows(bson.M{"creatorUserId": "u", "subEventDefinitions": bson.A{"skip", bson.M{}, bson.M{"tournamentGroupCapacityMin": 1}, stage, bson.M{"tournamentLeaderboardType": "Fifa"}}})
	for _, steps := range [][]bson.D{{event, fail}, {event, eventRows(bson.M{"_id": "r"}), fail}, {event, none, fail}, {event, none, none, fail}} {
		db = testdb.Offline(t, steps...)
		if _, err := TournamentGroups(ctx, db.DB, "e", "u", "u"); err == nil || len(db.Commands) != len(steps) {
			t.Fatal(err, db.Commands)
		}
	}
	db = testdb.Offline(t, none, defs, none, none, scheduledRoster(groupOwner("e", "s", "s:group:1"), "u"), none)
	state, err := TournamentGroups(ctx, db.DB, "e", "u", "u")
	if err != nil || !state.CanManage || len(state.Stages) != 2 || !state.Stages[0].Groups[0].ViewerAccepted || state.Stages[1].LeaderboardType != "Fifa" {
		t.Fatal(state, err)
	}
	for _, tc := range []struct {
		id, slot, sub string
		steps         []bson.D
		fail          bool
	}{
		{"", "", "s", nil, false}, {"e", "", "", nil, false}, {"e", "slot", "s", []bson.D{fail}, true},
		{"e", "slot", "s", []bson.D{none, none, fail}, true}, {"e", "", "x", []bson.D{event}, false},
		{"e", "slot", "s", []bson.D{none, none, event, none, none, none}, false},
	} {
		db = testdb.Offline(t, tc.steps...)
		g, err := TournamentStageGroups(ctx, db.DB, tc.id, tc.slot, tc.sub, "u")
		if (err != nil) != tc.fail || len(db.Commands) != len(tc.steps) || len(tc.steps) == 6 && len(g) != 1 {
			t.Fatal(g, err, db.Commands)
		}
	}
	runtime := eventRows(bson.M{"groupResourceMetricsByAssetOwnerId": bson.M{"s:group:1": bson.M{"asset": bson.M{"ignored": 1, "car": bson.M{"accepted": 2, "capacityMin": 3}}}}})
	manual := eventRows(bson.M{}, bson.M{"groupId": "b", "createdDate": "2"}, bson.M{"groupId": "a", "createdDate": "2"}, bson.M{"groupId": "s:group:1", "createdDate": "1", "name": "override", "capacityMin": 3})
	room := roomOwner("e", "s", "s:group:1")
	rooms := eventRows(bson.M{"ownerId": room}, bson.M{"ownerId": room, "userId": "admin", "organizerOnly": true, "status": "accepted"}, bson.M{"ownerId": room, "userId": "u", "status": "accepted"}, bson.M{"ownerId": roomOwner("e", "s", "a"), "userId": "v", "status": "pending"}, bson.M{"ownerId": roomOwner("e", "s", "b"), "userId": "w", "status": "I"})
	db = testdb.Offline(t, event, runtime, manual, rooms, none)
	g, err := TournamentStageGroups(ctx, db.DB, "e", "", "s", "u")
	if err != nil || len(g) != 3 || g[0].Name != "override" || g[0].MembersAccepted != 1 || g[0].ResourceMetricsByType["car"].CapacityMax != 3 || g[1].ID != "a" || g[1].MembersPending != 1 || g[2].MemberOwnerType != "event" {
		t.Fatal(g, err)
	}
	if groupOwner("", "s", "x") != "x" || groupOwner("e", "", "x") != "x" || groupOwner("e", "s", "e") != "e" || manualGroupID("r", []bson.M{{"groupId": "r:manual-group:2"}}) != "r:manual-group:3" {
		t.Fatal("owner ids")
	}
}
func TestChangeTournamentGroup(t *testing.T) {
	ctx := t.Context()
	type request = dto.EventTournamentGroupUpsertRequest
	none, fail, ok := eventRows(), testdb.Failure(), testdb.Written(1)
	admin := eventRows(bson.M{"ownerUserId": "u"})
	old := eventRows(bson.M{"_id": "g", "status": "A"})
	missing := testdb.Written(0)
	for _, tc := range []struct {
		q      request
		actor  string
		remove bool
		steps  []bson.D
		status int
	}{
		{request{}, "u", false, nil, 200}, {request{EventID: "e"}, "u", false, []bson.D{fail}, 503},
		{request{EventID: "e", SubEventID: "s"}, "", false, []bson.D{admin}, 200},
		{request{EventID: "e", SubEventID: "s"}, "u", true, []bson.D{admin}, 200},
		{request{EventID: "e", SubEventID: "s"}, "u", false, []bson.D{admin}, 200},
	} {
		db := testdb.Offline(t, tc.steps...)
		if _, code := ChangeTournamentGroup(ctx, db.DB, tc.actor, tc.q, tc.remove, EventLifecycleWork{}); code != tc.status {
			t.Fatal(tc, code)
		}
	}
	q := request{EventID: "e", SubEventID: "s", Name: " Team ", CapacityMin: new(int32(2)), CapacityMax: new(int32(-1))}
	edit := q
	edit.GroupID = "g"
	slot := q
	slot.SlotID = "e:slot:1"
	slotOnly := slot
	slotOnly.EventID = ""
	initial := func(steps ...bson.D) []bson.D { return append([]bson.D{admin, none, ok}, steps...) }
	withStage := scheduledEvent(scheduledStage("s"))
	withStage["admins"] = bson.A{"u"}
	for _, tc := range []struct {
		name    string
		q       request
		remove  bool
		steps   []bson.D
		status  int
		enqueue bool
	}{
		{"event", q, false, []bson.D{fail}, 503, false}, {"parent", slot, false, []bson.D{admin, fail}, 503, false},
		{"fallback", slot, false, []bson.D{admin, none, none}, 403, false}, {"access", q, false, []bson.D{old}, 403, false},
		{"slot", slot, false, []bson.D{none, none, admin, fail}, 503, false}, {"slot only", slotOnly, false, []bson.D{admin, none, fail}, 503, false},
		{"count", q, false, []bson.D{admin, none, testdb.DuplicateKey()}, 409, false},
		{"remove", edit, true, initial(fail), 503, false}, {"absent", edit, true, initial(missing, none, ok), 200, false}, {"deleted", edit, true, initial(ok, none, ok), 200, true},
		{"load", q, false, initial(fail), 503, false}, {"collision", q, false, initial(old), 409, false},
		{"restore", q, false, initial(eventRows(bson.M{"status": "D"}), ok, none, ok), 200, true},
		{"conflict", edit, false, initial(old, missing), 409, false}, {"refresh", edit, false, initial(old, ok, fail), 503, false},
		{"save count", q, false, initial(none, ok, none, fail), 503, false},
		{"enqueue", q, false, initial(none, ok, none, ok), 503, true}, {"state", q, false, []bson.D{eventRows(withStage), none, ok, none, ok, none, ok, fail}, 503, true},
		{"insert", q, false, initial(none, ok, none, ok), 200, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			var calls []string
			_, code := ChangeTournamentGroup(ctx, db.DB, "u", tc.q, tc.remove, tournamentWork(tc.name == "enqueue", &calls))
			if code != tc.status || len(db.Commands) != len(tc.steps) || tc.enqueue != slices.Equal(calls, []string{"e:u"}) {
				t.Fatal(code, len(db.Commands), calls)
			}
			if tc.name == "insert" && (db.Commands[4].Lookup("documents", "0", "name").StringValue() != "Team" || db.Commands[4].Lookup("documents", "0", "capacityMax").AsInt64() != 2) {
				t.Fatal(db.Commands)
			}
		})
	}
}
func TestLeaderboardRosterAndHistory(t *testing.T) {
	rows := []bson.M{{}, {"userId": "a", "role": "Admin", "status": "accepted"}, {"userId": "u", "status": "accepted"}, {"userId": "b", "role": "Manager", "status": "accepted", "actionAtIso": "now"}, {"userId": "u", "status": "accepted"}, {"userId": "d", "status": "disqualified"}, {"userId": "r", "status": "removed"}}
	players, states := rankingPlayers(rows, map[string]bson.M{"u": {"name": "User", "images": bson.A{"", "pic"}}})
	if len(players) != 3 || players[0].MemberID != "b" || players[2].MemberName != "User" || *players[2].AvatarURL != "pic" || states.state("g-member-1", "g") != "V" || signedScore(nil) != 0 {
		t.Fatal(players, states)
	}
	g := rankingGroup{GroupID: "g", ScoreRows: []scoreStanding{{MemberID: "d"}, {MemberID: "a"}, {MemberID: "u"}}, FifaRows: []fifaStanding{{MemberID: "d"}, {MemberID: "a"}, {MemberID: "u"}}}
	entries := []bson.M{{"entryType": "score", "memberId": "r", "scoreValue": 3}, {"entryType": "score", "memberId": "r", "scoreValue": -1}, {"entryType": "score", "memberId": "d", "scoreValue": 7}, {"entryType": "fifa", "homeMemberId": "a", "awayMemberId": "r", "homeScore": 1, "awayScore": 2}, {"entryType": "fifa", "homeMemberId": "r", "awayMemberId": "d", "homeScore": 1, "awayScore": 1}}
	loadScores(&g, entries)
	appendFormerPlayers(&g, states)
	positionStandings(&g)
	if len(g.ScoreRows) != 4 || len(g.FifaRows) != 4 || g.ScoreRows[3].Total != 2 || g.ScoreRows[2].Total != 0 || g.FifaRows[0].PositionLabel != "1" || g.FifaRows[3].PositionLabel != "R" {
		t.Fatal(g)
	}
}

func TestLeaderboardViews(t *testing.T) {
	none, fail := eventRows(), testdb.Failure()
	event := eventRows(scheduledEvent(scheduledStage("s")))
	user := bson.M{"userId": "u"}
	room := scheduledRoster(roomOwner("e", "s", "s:group:1"), "u")
	legacy := scheduledRoster("s:group:1", "u", "v")
	profiles := eventRows(bson.M{"userId": "u", "name": "First"}, bson.M{"userId": "u", "name": "Duplicate"})
	base := func(tail ...bson.D) []bson.D { return append([]bson.D{event, none, none}, tail...) }
	ctx := t.Context()
	if q, err := Leaderboard(ctx, nil, user, "", "s"); err != nil || len(q.Groups) > 0 {
		t.Fatal(q, err)
	}
	for _, tc := range []struct {
		name  string
		view  boardView
		steps []bson.D
		count int
	}{
		{"lookup", viewerBoard, []bson.D{fail}, -1}, {"runtime", viewerBoard, []bson.D{event, fail}, -1},
		{"no groups", viewerBoard, []bson.D{eventRows(scheduledEvent(bson.M{"id": "s"})), none}, 0},
		{"entries", viewerBoard, []bson.D{event, none, fail}, -1}, {"rosters", viewerBoard, base(fail), -1},
		{"permission", viewerBoard, base(room, none, fail), -1}, {"denied", viewerBoard, base(append(append([]bson.D{room, none}, eventPermission(false)...), none)...), 1},
		{"allowed", viewerBoard, base(append(append([]bson.D{room, none}, eventPermission(true)...), profiles)...), 1},
		{"profiles", viewerBoard, base(none, legacy, fail), -1}, {"legacy", viewerBoard, base(none, legacy, profiles), 1},
		{"eligible", tournamentBoard, base(none, legacy, fail), -1}, {"filtered", tournamentBoard, base(none, legacy, eventRows(bson.M{"ownerId": "e", "userId": "v", "status": "removed"})), 0},
		{"room", tournamentBoard, base(room, none, profiles), 1},
		{"audience", audienceOnly, []bson.D{event, none, none, legacy, scheduledRoster("e", "u")}, 1},
		{"empty", audienceOnly, []bson.D{event, none, none, none}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			q, err := readLeaderboard(ctx, db.DB, user, "e", "s", tc.view)
			if (err != nil) != (tc.count < 0) || err == nil && len(q.Groups) != tc.count || len(db.Commands) != len(tc.steps) {
				t.Fatal(q, err, len(db.Commands), len(tc.steps))
			}
			if tc.name == "denied" && q.Groups[0].Members[0].MemberName != "-----" || tc.name == "allowed" && q.Groups[0].Members[0].MemberName != "First" || tc.name == "audience" && len(q.Groups[0].Members) != 1 {
				t.Fatal(q)
			}
		})
	}
	rosters := groupRosters{groups: map[string][]bson.M{"a": {{"userId": "u"}}, "b": {{"userId": "u"}}}}
	db := testdb.Offline(t, scheduledRoster("e", "u"))
	selected, _, err := rosters.leaderboardMembers(ctx, db.DB, nil, "e", "s", []tournamentGroup{{ID: "a"}, {ID: "b"}}, audienceOnly)
	if err != nil || len(selected["a"]) != 1 || len(selected["b"]) != 1 || len(db.Commands) != 1 {
		t.Fatal(selected, err)
	}
}
func TestLeaderboardWrites(t *testing.T) {
	none, fail, ok := eventRows(), testdb.Failure(), testdb.Written(1)
	user := bson.M{"userId": "u"}
	type request = dto.EventLeaderboardEntryUpsertRequest
	valid := request{ActorUserID: "u", EventID: "e", SubEventID: "s", GroupID: "g", MemberID: "u", ScoreValue: new(int32(-5))}
	match := valid
	match.Mode = " FIFA "
	match.HomeMemberID = "v"
	match.AwayMemberID = "u"
	match.HomeScore = new(int32(-1))
	read := []bson.D{none, none}
	prev := eventRows(bson.M{"_id": "match", "syncKey": "kept"})
	for _, tc := range []struct {
		name    string
		q       request
		steps   []bson.D
		code    int
		enqueue bool
	}{
		{"anonymous", request{}, nil, 403, false}, {"other", request{ActorUserID: "x"}, nil, 403, false}, {"owner", request{ActorUserID: "u"}, nil, 403, false},
		{"access", valid, []bson.D{fail}, 503, false}, {"denied", valid, eventPermission(false), 403, false},
		{"slot", valid, eventPermission(false), 403, false}, {"stage", valid, nil, 200, false}, {"group", valid, []bson.D{fail}, 503, false},
		{"home", match, read, 200, false}, {"away", match, read, 200, false}, {"same", match, read, 200, false},
		{"member", valid, read, 200, false}, {"score", valid, read, 200, false},
		{"lookup", match, []bson.D{fail}, 503, false}, {"write", match, []bson.D{prev, testdb.Written(0)}, 409, false},
		{"enqueue", valid, []bson.D{ok}, 503, true}, {"negative", valid, []bson.D{ok, none, none}, 200, true},
		{"new", match, []bson.D{none, ok, none, none}, 200, true}, {"update", match, []bson.D{prev, ok, none, none}, 200, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := tc.q
			switch tc.name {
			case "slot":
				q.EventID = "e:slot:1"
			case "stage":
				q.SubEventID = ""
			case "group":
				q.GroupID = ""
			case "home":
				q.HomeMemberID = ""
			case "away":
				q.AwayMemberID = ""
			case "same":
				q.AwayMemberID = "v"
			case "member":
				q.MemberID = ""
			case "score":
				q.ScoreValue = nil
			case "update":
				q.HomeMemberID = "a"
			}
			steps := tc.steps
			if q.EventID != "" && tc.name != "access" && tc.name != "denied" {
				steps = append(eventPermission(true), steps...)
			}
			db := testdb.Offline(t, steps...)
			var calls []string
			_, code := UpsertLeaderboardEntry(t.Context(), db.DB, user, q, tournamentWork(tc.name == "enqueue", &calls))
			if code != tc.code || len(db.Commands) != len(steps) || tc.enqueue != slices.Equal(calls, []string{"e:u"}) {
				t.Fatal(code, len(db.Commands), len(steps), calls)
			}
			if tc.name == "negative" && db.Commands[4].Lookup("documents", "0", "scoreValue").AsInt64() != -5 {
				t.Fatal(db.Commands)
			}
			if tc.name == "new" && (db.Commands[5].Lookup("documents", "0", "pairKey").StringValue() != "u:v" || db.Commands[5].Lookup("documents", "0", "homeScore").AsInt64() != 0) {
				t.Fatal(db.Commands)
			}
			if tc.name == "update" && db.Commands[5].Lookup("updates", "0", "u", "$set", "syncKey").Type != 0 {
				t.Fatal("overwrote sync key")
			}
		})
	}
}
