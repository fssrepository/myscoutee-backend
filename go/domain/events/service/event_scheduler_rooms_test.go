package service

import (
	"github.com/fssrepository/myscoutee-backend/go/domain/affinity/api"
	"github.com/fssrepository/myscoutee-backend/go/domain/events/algorithm"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	accountdoc "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/document"
	"github.com/fssrepository/myscoutee-base/server/go/domain/notifications/document"
	jobs "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/service"
	"slices"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestPriorityBlockKeepsExistingAttendance(t *testing.T) {
	event := bson.M{"sourceId": "e", "creatorUserId": "host", "capacityTotal": 4}
	db := testdb.Offline(t, testdb.Rows("events", event), testdb.Rows("activityMembers",
		bson.M{"userId": "host", "role": "Admin", "status": "accepted"},
		bson.M{"userId": "member", "role": "Member", "status": "accepted"},
		bson.M{"userId": "invitee", "role": "Member", "status": "pending", "requestKind": "invite"},
		bson.M{"userId": "requester", "role": "Member", "status": "pending", "requestKind": "join"}))
	plan, err := prioritySnapshot(t.Context(), db.DB, event)
	if err != nil || plan.spots != 1 || !slices.Equal(plan.locked, []string{"host", "member", "invitee"}) || !slices.Equal(plan.requests, []string{"requester"}) {
		t.Fatal(plan, err)
	}
	graph := &api.GraphSnapshot{Users: []string{"host", "a", "b", "c"}, Edges: []api.Edge{
		{Left: "host", Right: "a", Weight: 10}, {Left: "host", Right: "b", Weight: 8}, {Left: "host", Right: "c", Weight: 6}}}
	p := algorithm.NewPlanner(graph)
	blocks := algorithm.Pairs{}
	blocks.Add("member", "host")
	blocks.Add("a", "member")
	blocks.Add("invitee", "b")
	blocks.Add("requester", "c")
	p.Restrict(blocks, nil)
	if got := p.PlanInviteBatch(graph.Users, plan.locked, plan.spots); !slices.Equal(got, []string{"c"}) {
		t.Fatal(got)
	}
	if len(db.Commands) != 2 || !slices.Equal(plan.locked, []string{"host", "member", "invitee"}) {
		t.Fatal("priority selection altered attendance or made extra reads")
	}
}

func TestRandomRoomRosterExcludesNonParticipants(t *testing.T) {
	rows := []bson.M{
		{"userId": "a", "status": "accepted"}, {"userId": "b", "status": "accepted"},
		{"userId": "host", "status": "accepted", "organizerOnly": true},
		{"userId": "c", "status": "pending"}, {"userId": "d", "status": "removed"},
		{"userId": "a", "status": "accepted"},
	}
	accepted, pending := orderedMemberIDs(rows, nil, nil)
	if !slices.Equal(accepted, []string{"a", "b"}) || !slices.Equal(pending, []string{"c"}) {
		t.Fatalf("accepted = %v, pending = %v", accepted, pending)
	}
}

func TestRandomRoomReplayDetectsRealMembershipChanges(t *testing.T) {
	for _, tc := range []struct {
		name  string
		extra bson.M
		same  bool
	}{
		{"historical removal", bson.M{"userId": "c", "status": "removed"}, true},
		{"pending invitation", bson.M{"userId": "c", "status": "pending"}, false},
		{"additional participant", bson.M{"userId": "c", "status": "accepted"}, false},
		{"duplicate membership", bson.M{"userId": "a", "status": "accepted"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := []bson.M{{"userId": "b", "status": "accepted"}, {"userId": "a", "status": "accepted"}, tc.extra}
			same, _ := exactMembership(rows, []string{"a", "b"})
			if same != tc.same {
				t.Fatalf("unchanged = %v, want %v", same, tc.same)
			}
		})
	}
}

func TestRandomRoomsRequireAnActiveStageAfterThePreviousOneFinishes(t *testing.T) {
	pool := stagePool{accepted: []string{"a", "b"}, stages: []bson.M{{"id": "first", "stageStatus": "A"}, {"id": "next", "stageStatus": "A"}}}
	if pool.eligible(1) != nil {
		t.Fatal("assigned a later stage while the first was active")
	}
	pool.stages[0]["stageStatus"] = "F"
	if pool.eligible(0) != nil || !slices.Equal(pool.eligible(1), pool.accepted) {
		t.Fatal("non-tournament handoff lost the accepted roster")
	}
}

func TestWeeklyRoomRound(t *testing.T) {
	wed := time.Date(2026, 12, 30, 3, 0, 0, 0, time.UTC)
	run := &jobs.JobRun{JobRule: jobs.JobRule{Key: RandomRule}, Started: wed, Config: &document.NotificationRuleConfig{
		ScheduleSlots: []*document.ScheduleSlot{{Frequency: "weekly", DayOfWeek: new(int32(3)), Time: "03:00", Timezone: "UTC"}},
	}}
	first := scheduledRoomRound(run)
	if !first.balance {
		t.Fatal("weekly jobs should be balanced by default")
	}
	run.Started = wed.AddDate(0, 0, 6)
	if scheduledRoomRound(run).suffix != first.suffix || first.suffix == "" {
		t.Fatal("retry changed room key")
	}
	run.Key = MetRule
	run.Config.Parameters = []document.ParameterField{
		{Key: "jobs.process.randomGroups.requireGenderBalance", TextValue: "false"},
		{Key: "jobs.process.randomGroups.excludeAfterSecondMeeting", TextValue: "true"},
	}
	met := scheduledRoomRound(run)
	if met.balance || !met.excludeRepeat || !first.balance {
		t.Fatal("room rules changed together")
	}
	if first.suffix == met.suffix {
		t.Fatal("jobs share room")
	}
	run.Started = wed.AddDate(0, 0, 7)
	if scheduledRoomRound(run).suffix == met.suffix {
		t.Fatal("reused old room")
	}
	for _, tc := range []struct {
		status       string
		settings     bson.M
		fresh, again bool
	}{
		{"public", nil, true, false},
		{"public", bson.M{"enabled": true, "newContacts": false, "met": true}, false, true},
		{"public", bson.M{"enabled": true, "newContacts": true, "met": true}, true, true},
		{"public", bson.M{"enabled": false, "newContacts": true, "met": true}, false, false},
		{"friends only", bson.M{"enabled": true, "met": true}, false, false},
		{"inactive", bson.M{"enabled": true, "met": true}, false, false},
	} {
		u := bson.M{"profileStatus": tc.status, "gameSettings": tc.settings}
		if first.participates(u) != tc.fresh || met.participates(u) != tc.again {
			t.Errorf("choices %+v", tc)
		}
	}
}

func TestWeeklyRoomPartitionRespectsPersonalMeetingLimit(t *testing.T) {
	graph := &api.GraphSnapshot{Users: []string{"a", "b", "c", "d"}}
	var history []accountdoc.UserFriendship
	for i, a := range graph.Users {
		for _, b := range graph.Users[i+1:] {
			graph.Edges = append(graph.Edges, api.Edge{Left: a, Right: b, Weight: 10})
			history = append(history, accountdoc.UserFriendship{LeftUserID: a, RightUserID: b, FirstEventID: "x", LastEventID: "x"})
		}
	}
	history[0].LastEventID = "y" // a and b already met twice
	for _, uid := range []string{"a", "b"} {
		planner := algorithm.NewPlanner(graph)
		planner.Restrict(nil, previousPairs(history, false, map[string]bool{uid: true}))
		rooms := planner.PlanGroups(graph.Users, []algorithm.GroupRange{{Min: 3, Max: 3}}, nil)
		if len(rooms) != 1 || len(rooms[0]) != 3 || slices.Contains(rooms[0], "a") && slices.Contains(rooms[0], "b") {
			t.Fatalf("repeat through a mutual acquaintance for %s: %v", uid, rooms)
		}
	}
}

func TestWeeklyRoomPastMeetings(t *testing.T) {
	rows := []accountdoc.UserFriendship{
		{LeftUserID: "a", RightUserID: "b", FirstEventID: "x", LastEventID: "x"},
		{LeftUserID: "a", RightUserID: "c", FirstEventID: "x", LastEventID: "y"},
	}
	all, first := previousPairs(rows, false, nil), previousPairs(rows, true, nil)
	for _, uid := range []string{"a", "c"} {
		personal := previousPairs(rows, false, map[string]bool{uid: true})
		if personal["a"]["c"] || personal["c"]["a"] || !personal["a"]["b"] {
			t.Fatalf("repeat restriction not applied symmetrically for %s", uid)
		}
	}
	if !previousPairs(rows, false, map[string]bool{"b": true})["a"]["c"] {
		t.Fatal("unrelated member affected a pair")
	}
	if !all["c"]["a"] || !first["b"]["a"] || first["a"]["c"] || first["a"]["d"] {
		t.Fatal("incorrect meeting policy")
	}
}

func TestPlanIndexPreservesFriendshipNames(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		var rows []bson.M
		left := "leftUserId_1"
		if legacy {
			left = "leftUserId"
			rows = append(rows, bson.M{"name": left, "key": bson.M{left: 1}, "v": 2})
		}
		db := testdb.Offline(t, testdb.Rows("userFriendships", rows...), testdb.Written(2), testdb.Written(1))
		if err := EnsurePlanIndex(t.Context(), db.DB); err != nil {
			t.Fatal(err)
		}
		cmd := db.Commands[1]
		if cmd.Lookup("indexes", "0", "name").StringValue() != left ||
			cmd.Lookup("indexes", "1", "name").StringValue() != "rightUserId_1" ||
			db.Commands[2].Lookup("createIndexes").StringValue() != "schedulerPlanMarkers" {
			t.Fatal(db.Commands)
		}
	}
}

func TestWeeklySixSeatBalance(t *testing.T) {
	graph := &api.GraphSnapshot{Users: []string{"a", "b", "c", "d", "e", "f"}}
	met := algorithm.Pairs{}
	for i, a := range graph.Users {
		for _, b := range graph.Users[:i] {
			graph.Edges = append(graph.Edges, api.Edge{Left: a, Right: b, Weight: 1})
			met.Add(a, b)
		}
	}
	for _, key := range []string{RandomRule, MetRule} {
		run := &jobs.JobRun{Config: &document.NotificationRuleConfig{}}
		run.Key = key
		round := scheduledRoomRound(run)
		planner := algorithm.NewPlanner(graph)
		if round.met {
			planner.Restrict(nil, met)
		}
		genders := map[string]string{"a": "man", "b": "man", "c": "man", "d": "woman", "e": "woman", "f": "woman"}
		if rooms := weeklyPlans(planner, graph.Users[:5], genders, 6, "weekly:", nil); len(rooms) != 0 {
			t.Fatal(rooms)
		}
		if rooms := weeklyPlans(planner, graph.Users, genders, 6, "weekly:", nil); len(rooms) != 1 || !slices.Equal(rooms[0].Members, graph.Users) {
			t.Fatalf("%s 3+3: %v", key, rooms)
		}
		genders["d"] = "man"
		if rooms := weeklyPlans(planner, graph.Users, genders, 6, "weekly:", nil); len(rooms) != 0 {
			t.Fatalf("%s 4+2: %v", key, rooms)
		}
	}
}
