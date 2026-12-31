package gen

import (
	"reflect"
	"slices"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/events/algorithm"
)

func TestMingleTableSelection(t *testing.T) {
	ids := []string{"a", "b", "c", "d", "e", "f", "g"}
	genders := map[string]string{" a ": " Man ", "b": "man", "c": "man", "d": "woman", "e": "woman", "f": "woman"}
	for _, tc := range []struct {
		name string
		q    MingleRequest
		want []MingleTable
	}{
		{"repeat partners", MingleRequest{Members: ids[:4], Previous: [][]string{{"a", "b"}, {"c", "d"}, {"a", "b"}, {"c", "d"}}}, []MingleTable{{1, []string{"a", "c"}}, {2, []string{"b", "d"}}}},
		{"rotate through overflow", MingleRequest{Members: ids[:5], Round: 3, TableNumbers: []int{-1, 6, 6}}, []MingleTable{{6, []string{"a", "e"}}}},
		{"balance without unknowns", MingleRequest{Members: ids, Balance: true, Genders: genders, GroupSize: 3}, []MingleTable{{1, []string{"a", "c", "e"}}, {2, []string{"b", "d", "f"}}}},
		{"balanced rotation", MingleRequest{Members: ids, Balance: true, Genders: genders, Round: 2, TableNumbers: []int{9}}, []MingleTable{{9, []string{"b", "e"}}}},
		{"only one category", MingleRequest{Members: ids[:3], Balance: true, Genders: genders}, []MingleTable{}},
		{"no available seats", MingleRequest{Members: ids, Balance: true, Genders: genders, TableNumbers: []int{0}}, []MingleTable{}},
		{"no donor", MingleRequest{Members: ids[:3]}, []MingleTable{{1, []string{"a", "c"}}, {2, []string{"b"}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.q.Generate(); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestMinglePreservesBlocksAndAvoidsSingletons(t *testing.T) {
	p := algorithm.StableGroupPlanner{Weights: map[string]map[string]float64{"b": {"a": 1}, "c": {"a": 1}}, Blocked: algorithm.Pairs{}}
	q := MingleRequest{Graph: p, Members: []string{"a", "b", "c", "d"}, GroupSize: 3}
	if got := q.Generate(); len(got) != 2 || !slices.Equal(got[0].Members, []string{"a", "b"}) || !slices.Equal(got[1].Members, []string{"c", "d"}) {
		t.Fatal(got)
	}
	p.Blocked.Add("c", "d")
	if got := q.Generate(); len(got) != 2 || len(got[0].Members) != 3 || !slices.Equal(got[1].Members, []string{"d"}) {
		t.Fatal(got)
	}
	q.Members = []string{"c", "d"}
	if got := q.Generate(); got != nil {
		t.Fatal(got)
	}
}

func TestRandomMingleSeatsEachMemberOnce(t *testing.T) {
	ids := []string{"a", "b", "c", "d", "e", "f", "g", "h"}
	tables := (MingleRequest{Members: ids, Random: true, GroupSize: 4, Previous: [][]string{ids}}).Generate()
	if len(tables) != 2 || len(tables[0].Members) != 4 || len(tables[1].Members) != 4 {
		t.Fatal(tables)
	}
	seated := slices.Concat(tables[0].Members, tables[1].Members)
	slices.Sort(seated)
	if !slices.Equal(seated, ids) {
		t.Fatal(tables)
	}
}

func TestMingleTransfersFromFirstOfTwoFullTables(t *testing.T) {
	q := MingleRequest{Members: []string{"a", "b", "c", "d", "e", "f", "g", "h", "i"}, GroupSize: 4}
	q.Graph.Weights = map[string]map[string]float64{
		"c": {"b": 1}, "d": {"b": 1}, "e": {"b": 1}, "g": {"f": 1}, "h": {"f": 1}, "i": {"f": 1},
	}
	want := []MingleTable{{1, []string{"a", "e"}}, {2, []string{"b", "c", "d"}}, {3, []string{"f", "g", "h", "i"}}}
	if got := q.Generate(); !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}

	// A larger second table needs no change when nobody sits alone.
	q.Graph.Weights = map[string]map[string]float64{
		"b": {"a": 1}, "c": {"a": 1}, "e": {"d": 1}, "f": {"d": 1}, "g": {"d": 1},
	}
	want = []MingleTable{{1, []string{"a", "b", "c"}}, {2, []string{"d", "e", "f", "g"}}, {3, []string{"h", "i"}}}
	if got := q.Generate(); !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
}
