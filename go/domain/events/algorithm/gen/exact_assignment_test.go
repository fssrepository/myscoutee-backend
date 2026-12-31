package gen

import (
	"slices"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/affinity/api"
	"github.com/fssrepository/myscoutee-backend/go/domain/events/algorithm"
)

func TestExactAssignmentsRespectRestrictionsWithoutAffinity(t *testing.T) {
	users := []string{"a", "b", "c", "d"}
	pair := algorithm.GroupRange{Min: 2, Max: 2}
	for _, tc := range []struct {
		name   string
		locked []string
		want   []string
	}{
		{"free", nil, []string{"a", "b"}}, {"gender", nil, []string{"a", "c"}}, {"anchored", []string{"a"}, []string{"a", "c"}}, {"met", nil, []string{"a", "d"}}, {"connected", nil, []string{"a", "b"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snapshot := &api.GraphSnapshot{Users: users}
			if tc.name == "connected" {
				snapshot.Edges = []api.Edge{{Left: "a", Right: "b", Weight: 1}, {Left: "c", Right: "d", Weight: 1}}
			}
			p := algorithm.NewPlanner(snapshot)
			switch tc.name {
			case "gender", "anchored":
				p.Genders = map[string]string{"a": "man", "b": "man", "c": "woman", "d": "woman"}
			case "met":
				met := algorithm.Pairs{}
				met.Add("a", "d")
				met.Add("b", "c")
				p.Restrict(nil, met)
			}
			targets := []GroupTarget{{GroupID: "x", Range: pair, Locked: tc.locked}, {GroupID: "y", Range: pair}}
			plans, ok := GenerateTargets(p, users, targets, nil, true)
			if !ok || len(plans) != 2 || !slices.Equal(plans[0].Members, tc.want) || !p.Valid(plans[1].Members) {
				t.Fatal(plans, ok)
			}
			all := slices.Concat(plans[0].Members, plans[1].Members)
			slices.Sort(all)
			if !slices.Equal(all, users) {
				t.Fatal(all)
			}
		})
	}
}

func TestExactAssignmentRejectsUnusableTargets(t *testing.T) {
	ids := []string{"a", "b", "c"}
	p := algorithm.NewPlanner(&api.GraphSnapshot{Users: ids})
	pair := algorithm.GroupRange{Min: 2, Max: 2}
	x := GroupTarget{GroupID: "x", Range: pair, Locked: ids[:2]}
	for _, tc := range []struct {
		name   string
		target GroupTarget
	}{
		{"duplicate", x},
		{"duplicate with higher minimum", GroupTarget{GroupID: "x", Range: algorithm.GroupRange{Min: 3, Max: 3}}},
		{"duplicate with lower maximum", GroupTarget{GroupID: "x", Range: algorithm.GroupRange{Min: 1, Max: 1}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, ok := GenerateTargets(p, ids[:2], []GroupTarget{tc.target, x}, nil, true); ok || got != nil {
				t.Fatal(got)
			}
		})
	}
	if got, ok := GenerateTargets(p, ids, []GroupTarget{{Range: pair, Locked: ids}}, nil, true); ok || got != nil {
		t.Fatal(got)
	}
	if got, ok := GenerateTargets(p, ids, nil, nil, true); !ok || got != nil {
		t.Fatal(got)
	}
	for _, exact := range []bool{false, true} {
		if got, ok := GenerateTargets(p, []string{"unknown"}, []GroupTarget{x}, nil, exact); !ok || len(got) != 0 && len(got[0].Members) != 0 {
			t.Fatal(got)
		}
	}
	p.Blocked = algorithm.Pairs{}
	p.Blocked.Add("a", "b")
	if got, ok := GenerateTargets(p, ids[:2], []GroupTarget{x}, nil, true); ok || got != nil {
		t.Fatal(got)
	}
	p.Blocked = nil
	p.Genders = map[string]string{"a": "man", "b": "man"}
	if got, ok := GenerateTargets(p, ids[:2], []GroupTarget{x}, nil, true); ok || got != nil {
		t.Fatal(got)
	}
	if got := fallbackGroups(p, ids, []algorithm.GroupRange{{Min: 2, Max: 3}}); len(got) != 0 {
		t.Fatal(got)
	}
	if got := fallbackGroups(p, ids, []algorithm.GroupRange{{Min: 1, Max: 3}}); len(got) != 0 {
		t.Fatal(got)
	}
	if got := fallbackGroups(algorithm.StableGroupPlanner{}, ids, []algorithm.GroupRange{pair, {Min: 1, Max: -1}}); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestExactPlansRejectConflictingAndRepeatedMembers(t *testing.T) {
	pair := algorithm.GroupRange{Min: 2, Max: 2}
	targets := []GroupTarget{{GroupID: "x", Range: pair}, {GroupID: "y", Range: pair}}
	for _, tc := range []struct {
		name   string
		second []string
	}{
		{"already assigned", []string{"a", "c"}}, {"not invited", []string{"c", "other"}}, {"blocked", []string{"c", "d"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := algorithm.StableGroupPlanner{Blocked: algorithm.Pairs{}}
			p.Blocked.Add("c", "d")
			pool := map[string]bool{"a": true, "b": true, "c": true, "d": true}
			assigned := map[string][]string{"x": {"a", "b"}, "y": tc.second}
			if got, ok := appendExactPlans(nil, p, targets, assigned, pool); ok || got != nil {
				t.Fatal(got)
			}
		})
	}
}
