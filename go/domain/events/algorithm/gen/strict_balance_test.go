package gen

import (
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/affinity/api"
	"github.com/fssrepository/myscoutee-backend/go/domain/events/algorithm"
)

func TestRoomRangeWithStrictBalance(t *testing.T) {
	ids := []string{"a", "b", "c", "d", "e", "f"}
	graph := &api.GraphSnapshot{Users: ids}
	for i, a := range ids {
		for _, b := range ids[:i] {
			graph.Edges = append(graph.Edges, api.Edge{Left: a, Right: b, Weight: 1})
		}
	}
	genders := map[string]string{"a": "man", "b": "man", "c": "woman", "d": "woman", "e": "man", "f": "man"}
	for _, tc := range []struct {
		name          string
		users, locked []string
		min, max      int
		balance       bool
		want          int
	}{
		{"pair", ids[1:3], nil, 2, 4, true, 2},
		{"two men one woman", ids[:3], nil, 2, 4, true, 2},
		{"one man two women", ids[1:4], nil, 2, 4, true, 2},
		{"four balanced", ids[:4], nil, 2, 4, true, 4},
		{"three men one woman", []string{"a", "b", "c", "e"}, nil, 2, 4, true, 2},
		{"odd permitted without balance", ids[:3], nil, 2, 4, false, 3},
		{"odd minimum", ids[:3], nil, 3, 4, true, 0},
		{"fixed odd", ids[:4], nil, 3, 3, true, 0},
		{"locked man", ids[:3], ids[:1], 2, 4, true, 2},
		{"locked pair", ids[:3], ids[1:3], 2, 4, true, 2},
		{"locked two men", ids[:3], ids[:2], 2, 4, true, 0},
		{"complete locked trio", ids[:4], ids[:3], 2, 4, true, 4},
		{"four men two women", ids, nil, 6, 6, true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := algorithm.NewPlanner(graph)
			if tc.balance {
				p.Genders = genders
			}
			targets := []GroupTarget{{GroupID: "room", Range: algorithm.GroupRange{Min: tc.min, Max: tc.max}, Locked: tc.locked}}
			plans, ok := GenerateTargets(p, tc.users, targets, genders, false)
			if !ok || (tc.want == 0 && len(plans) != 0) || (tc.want > 0 && (len(plans) != 1 || len(plans[0].Members) != tc.want)) {
				t.Fatalf("got %+v, ok=%v, want %d members", plans, ok, tc.want)
			}
			if tc.balance && len(plans) > 0 {
				men := 0
				for _, id := range plans[0].Members {
					if genders[id] == "man" {
						men++
					}
				}
				if men*2 != tc.want {
					t.Fatalf("unbalanced room %v", plans[0].Members)
				}
			}
		})
	}
}

func TestExactBalancedRoomsWithoutAffinity(t *testing.T) {
	ids := []string{"a", "b", "c", "d", "e", "f"}
	p := algorithm.NewPlanner(&api.GraphSnapshot{Users: ids})
	p.Genders = map[string]string{"a": "man", "b": "man", "c": "man", "d": "woman", "e": "woman", "f": "woman"}
	targets := []GroupTarget{
		{GroupID: "one", Range: algorithm.GroupRange{Min: 2, Max: 3}},
		{GroupID: "two", Range: algorithm.GroupRange{Min: 2, Max: 4}},
	}
	if plans, ok := GenerateTargets(p, ids, targets, nil, true); !ok || len(plans) != 2 || len(plans[0].Members) != 2 || len(plans[1].Members) != 4 {
		t.Fatal(plans, ok)
	}
	if plans, ok := GenerateTargets(p, ids[1:4], targets[:1], nil, true); ok || len(plans) != 0 {
		t.Fatal(plans, ok)
	}
}
