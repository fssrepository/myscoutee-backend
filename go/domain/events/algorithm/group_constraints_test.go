package algorithm

import (
	"math"
	"reflect"
	"slices"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/affinity/api"
)

func TestIncomingGroupLimits(t *testing.T) {
	for _, tc := range []struct{ min, max, incoming, stage, want int32 }{
		{1, 2, 8, 4, 2}, {1, 2, 2, 2, 1}, {1, 2, 8, 0, 4}, {1, 2, 0, 4, 2}, {0, 0, 8, 4, 0},
		{-1, -2, 8, 8, 0}, {6, 7, 8, 8, 1}, {5, 7, 12, 12, 2}, {1, 3, 10, 10, 4}, {0, 3, 10, 10, 4},
		{1, 1, math.MaxInt32, math.MaxInt32, math.MaxInt32}, {3, 1, 9, 9, 3}, {1, 2, 0, 0, 0}, {2, 4, -1, 12, 3},
	} {
		if got := CountForIncoming(tc.min, tc.max, tc.incoming, tc.stage); got != tc.want {
			t.Errorf("%+v => %d", tc, got)
		}
	}
}

func TestRestrictedInvitesUseOnlyMutualEligiblePairs(t *testing.T) {
	p := NewPlanner(&api.GraphSnapshot{Users: []string{"d"}, Edges: []api.Edge{
		{Left: "a", Right: "a", Weight: 5}, {Left: "", Right: "a", Weight: 1}, {Left: "a", Right: "", Weight: 1},
		{Left: "a", Right: "b", Weight: 3}, {Left: "b", Right: "a", Weight: 1}, {Left: "b", Right: "c", Weight: 7},
	}})
	met := Pairs{}
	met.Add("a", "a")
	met.Add("", "a")
	met.Add("b", "")
	met.Add("a", "b")
	met.Add("b", "a")
	p.Restrict(nil, met)
	if len(met) != 2 || len(p.Weights) != 4 || p.Weights["b"]["a"] != 3 || len(p.Weights["c"]) != 0 {
		t.Fatal(met, p.Weights)
	}
	if !p.Valid([]string{"b", "a"}) || p.Valid([]string{"a", "c"}) {
		t.Fatal("meeting constraint ignored")
	}
	if got := p.PlanInviteBatch([]string{"a", "b", "absent", "c", "d"}, nil, 4); !slices.Equal(got, []string{"a", "b"}) {
		t.Fatal(got)
	}
	if got := p.PlanInviteBatch([]string{"c", "d", "absent"}, []string{"missing"}, 2); len(got) != 0 {
		t.Fatal(got)
	}
	p.Genders = map[string]string{"a": "man"}
	if p.Valid([]string{"a", "b"}) {
		t.Fatal("missing gender accepted")
	}
}

func TestPlanGroupsUsesFeasiblePrefixAcrossComponents(t *testing.T) {
	graph, _ := roomGraph(7, 2)
	graph.Edges[1].Weight = 5
	p := NewPlanner(graph)
	ids := append(slices.Clone(graph.Users), "absent", graph.Users[0])
	if got := p.PlanGroups(ids, []GroupRange{{2, 2}, {2, 2}, {3, 3}}, nil); !reflect.DeepEqual(got, [][]string{graph.Users[2:4], graph.Users[:2]}) {
		t.Fatal(got)
	}
	if got := p.PlanGroups(ids, []GroupRange{{3, 4}}, nil); len(got) != 0 {
		t.Fatal(got)
	}
	if got, ok := p.targetRooms(nil, 0, nil, 0); !ok || len(got) != 0 {
		t.Fatal(got, ok)
	}
	graph, _ = roomGraph(6, 4)
	graph.Edges[3].Weight = 8
	p = NewPlanner(graph)
	parts := p.components(graph.Users)
	if got := p.withoutGroup(parts, 1, graph.Users[:2]); !reflect.DeepEqual(got, p.components(graph.Users[2:])) {
		t.Fatal(got)
	}
}

func TestPlanGroupsRechecksQuotasAfterRoomSplit(t *testing.T) {
	graph := &api.GraphSnapshot{Users: []string{"a", "b", "c", "d"}, Edges: []api.Edge{
		{Left: "a", Right: "b", Weight: 10}, {Left: "a", Right: "c", Weight: 3}, {Left: "a", Right: "d", Weight: 2},
	}}
	p := NewPlanner(graph)
	p.Genders = map[string]string{"a": "man", "b": "man", "c": "woman", "d": "woman"}
	if got := p.PlanGroups(graph.Users, []GroupRange{{2, 3}, {2, 2}}, nil); !reflect.DeepEqual(got, [][]string{{"a", "c"}}) {
		t.Fatal(got)
	}
	if p.swapPair([]string{"a"}, []string{"d"}, nil) || p.swapPair([]string{"a"}, []string{"b"}, map[string]string{"a": "locked"}) {
		t.Fatal("moved across category")
	}
}

func TestPlanGroupsUsesPairsUnderOddMaximum(t *testing.T) {
	// The strongest edge joins two men. Each pair must still have one of each.
	for _, tc := range []struct {
		name, partner string
		want          [][]string
	}{
		{"another partner", "a", [][]string{{"a", "c"}, {"b", "d"}}},
		{"no eligible partner", "b", [][]string{{"b", "c"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snapshot := &api.GraphSnapshot{Users: []string{"a", "b", "c", "d", "spare"}, Edges: []api.Edge{
				{Left: "a", Right: "b", Weight: 10}, {Left: tc.partner, Right: "c", Weight: 3}, {Left: "b", Right: "d", Weight: 1},
			}}
			p := NewPlanner(snapshot)
			p.Genders = map[string]string{"a": "man", "b": "man", "c": "woman", "d": "woman", "spare": "woman"}
			got := p.PlanGroups(snapshot.Users, []GroupRange{{2, 3}, {2, 2}}, nil)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestPlanGroupsRejectsIncompleteOrConflictingReplacementPair(t *testing.T) {
	graph := &api.GraphSnapshot{Users: []string{"a", "b", "c", "d", "spare"}, Edges: []api.Edge{
		{Left: "a", Right: "b", Weight: 10}, {Left: "a", Right: "c", Weight: 2}, {Left: "b", Right: "d", Weight: 1},
	}}
	p := NewPlanner(graph)
	p.Genders = map[string]string{"a": "man", "b": "man", "c": "man", "d": "man", "spare": "woman"}
	rooms := []GroupRange{{2, 3}, {2, 2}}
	if got := p.PlanGroups(graph.Users, rooms, nil); len(got) != 0 {
		t.Fatal(got)
	}
	// A one-sided exclusion must still be checked when reducing a table to two.
	p.Genders["c"], p.Genders["d"] = "woman", "woman"
	p.Blocked = Pairs{"c": {"a": true}}
	if got := p.PlanGroups(graph.Users, rooms, nil); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestSmallerPairRetainsQuotaWithinOneTarget(t *testing.T) {
	graph := &api.GraphSnapshot{Users: []string{"a", "b", "c", "d"}, Edges: []api.Edge{
		{Left: "a", Right: "b", Weight: 10}, {Left: "a", Right: "c", Weight: 3}, {Left: "b", Right: "d", Weight: 1},
	}}
	p := NewPlanner(graph)
	p.Genders = map[string]string{"a": "man", "b": "man", "c": "woman", "d": "man"}
	p.Genders["c"] = "man"
	if got, ok := p.targetRooms(p.components(graph.Users), 4, []GroupRange{{Min: 2, Max: 4}}, 2); ok || len(got) != 0 {
		t.Fatal(got)
	}
	p.Genders["c"] = "woman"
	for _, conflict := range []bool{false, true} {
		if conflict {
			p.Blocked = Pairs{"c": {"a": true}}
		}
		got, ok := p.targetRooms(p.components(graph.Users), 4, []GroupRange{{Min: 2, Max: 4}}, 2)
		if ok == conflict || ok && !reflect.DeepEqual(got, [][]string{{"a", "c"}}) {
			t.Fatal(got, ok)
		}
	}
}

func TestLockedMemberConsumesInviteQuota(t *testing.T) {
	p := NewPlanner(&api.GraphSnapshot{Edges: []api.Edge{{Left: "a", Right: "b", Weight: 9}, {Left: "a", Right: "c", Weight: 1}}})
	p.Genders = map[string]string{"a": "man", "b": "man", "c": "woman"}
	if got := p.PlanInviteBatch([]string{"b", "c"}, []string{"a"}, 1); !slices.Equal(got, []string{"c"}) {
		t.Fatal(got)
	}
}
