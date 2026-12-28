package algorithm

import (
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/affinity/api"
)

func roomGraph(n, width int) (*api.GraphSnapshot, []GroupRange) {
	graph := &api.GraphSnapshot{}
	rooms := make([]GroupRange, n/6)
	for i := range rooms {
		rooms[i] = GroupRange{6, 6}
	}
	for i := range n {
		id := fmt.Sprintf("%05d", i)
		if i%width != 0 {
			graph.Edges = append(graph.Edges, api.Edge{Left: graph.Users[i-1], Right: id, Weight: 1})
		}
		graph.Users = append(graph.Users, id)
	}
	return graph, rooms
}

func BenchmarkPlanRooms(b *testing.B) {
	for _, width := range []int{6, 600} {
		graph, rooms := roomGraph(600, width)
		p := NewPlanner(graph)
		b.Run(fmt.Sprintf("component-%d", width), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				b.ReportMetric(float64(len(p.PlanGroups(graph.Users, rooms, nil))), "rooms/op")
			}
		})
	}
}

func TestPlanGroupComponentSplit(t *testing.T) {
	graph, _ := roomGraph(24, 8)
	p := NewPlanner(graph)
	parts := p.components(graph.Users)
	for i, c := range parts {
		for _, remove := range [][]string{c.ids[:6], c.ids[3:5], c.ids[1:7], c.ids[:]} {
			left := slices.DeleteFunc(slices.Clone(graph.Users), func(id string) bool { return slices.Contains(remove, id) })
			got, want := p.withoutGroup(parts, i, remove), p.components(left)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("removed %v: got %v, want %v", remove, got, want)
			}
			if !reflect.DeepEqual(parts, p.components(graph.Users)) {
				t.Fatal("mutated previous branch")
			}
		}
	}
}

func TestPlanGroupSwapOrder(t *testing.T) {
	rng := rand.New(rand.NewPCG(8, 27))
	for sample := 0; sample < 120; sample++ {
		graph, _ := roomGraph(30, 6)
		for i, a := range graph.Users {
			for _, b := range graph.Users[:i] {
				if rng.IntN(10) <= sample%10 {
					graph.Edges = append(graph.Edges, api.Edge{Left: a, Right: b, Weight: float64(rng.IntN(10))})
				}
			}
		}
		p := NewPlanner(graph)
		var got, want [][]string
		for g := range slices.Chunk(graph.Users, 6) {
			got = append(got, slices.Clone(g))
			want = append(want, slices.Clone(g))
		}
		p.improve(got, nil)
		improveAll(p, want)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("graph %d: got %v, want %v", sample, got, want)
		}
	}
}

func improveAll(p StableGroupPlanner, groups [][]string) {
	for pass := 0; pass < 5; pass++ {
		changed := false
		for i, left := range groups {
			for _, right := range groups[i+1:] {
				if p.swapPair(left, right, nil) {
					changed = true
				}
			}
		}
		if !changed {
			break
		}
	}
}

// Only A-B, B-C and D-E have positive cross-group edges.
func BenchmarkPlanSwap(b *testing.B) {
	graph, _ := roomGraph(30, 6)
	for _, pair := range [][2]int{{0, 1}, {1, 2}, {3, 4}, {0, 4}} {
		w := 1.0
		if pair[0] == 0 && pair[1] == 4 {
			w = 0
		}
		graph.Edges = append(graph.Edges, api.Edge{Left: graph.Users[6*pair[0]], Right: graph.Users[6*pair[1]], Weight: w})
	}
	p := NewPlanner(graph)
	groups := slices.Collect(slices.Chunk(slices.Clone(graph.Users), 6))
	for _, name := range []string{"all", "neighbors"} {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if name == "all" {
					improveAll(p, groups)
				} else {
					p.improve(groups, nil)
				}
			}
			if !slices.Equal(slices.Concat(groups...), graph.Users) {
				b.Fatal("unexpected swap")
			}
		})
	}
}

func TestPriorityBlock(t *testing.T) {
	for _, weight := range []float64{0, 100} {
		graph := &api.GraphSnapshot{Users: []string{"a", "b", "c", "d", "e"}, Edges: []api.Edge{
			{Left: "a", Right: "b", Weight: 10}, {Left: "c", Right: "b", Weight: 9},
			{Left: "a", Right: "c", Weight: weight}, {Left: "d", Right: "b", Weight: 1},
			{Left: "e", Right: "c", Weight: 2}}}
		p := NewPlanner(graph)
		blocks := Pairs{}
		blocks.Add("c", "a")
		p.Restrict(blocks, nil)
		if p.GroupWeight("a", []string{"c"}) != 0 {
			t.Fatal("blocked score")
		}
		if got := p.PlanInviteBatch(graph.Users, []string{"a"}, 2); !slices.Equal(got, []string{"b", "d"}) {
			t.Fatalf("locked: %v", got)
		}
		rooms := p.PlanGroups(graph.Users, []GroupRange{{3, 3}, {2, 2}}, nil)
		if !reflect.DeepEqual(rooms, [][]string{{"a", "b", "d"}, {"c", "e"}}) {
			t.Fatalf("rooms: %v", rooms)
		}
		if !p.Compatible("c", []string{"a", "b"}, "a") || p.Compatible("c", []string{"a", "b"}, "b") {
			t.Fatal("swap check")
		}
	}
}

func BenchmarkPlanBlocks(b *testing.B) {
	graph, rooms := roomGraph(600, 6)
	for _, n := range []int{0, 1, 100} {
		p := NewPlanner(graph)
		pairs := Pairs{}
		for i, id := range graph.Users {
			for j := 0; j < n; j++ {
				pairs.Add(id, graph.Users[(i+6+j)%len(graph.Users)])
			}
		}
		p.Restrict(pairs, nil)
		b.Run(fmt.Sprintf("blocks-%d", n), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				b.ReportMetric(float64(len(p.PlanGroups(graph.Users, rooms, nil))), "rooms/op")
			}
		})
	}
}

func BenchmarkComponentRemoval(b *testing.B) {
	graph, _ := roomGraph(10000, 10000)
	graph.Edges = slices.DeleteFunc(graph.Edges, func(e api.Edge) bool { return e.Right == "06000" || e.Right == "09000" })
	p := NewPlanner(graph)
	parts := p.components(graph.Users)
	picked := graph.Users[9000:9006]
	remaining := slices.Concat(graph.Users[:9000], graph.Users[9006:])
	full := p.components(remaining)
	if !reflect.DeepEqual(full, p.withoutGroup(parts, 0, picked)) {
		b.Fatal("component order changed")
	}
	b.Run("all", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			p.components(remaining)
		}
	})
	b.Run("affected", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			p.withoutGroup(parts, 0, picked)
		}
	})
}

func TestPlanGroupSwapWithBlock(t *testing.T) {
	graph := &api.GraphSnapshot{Users: []string{"a", "b", "c", "d"}, Edges: []api.Edge{{Left: "a", Right: "c", Weight: 5}}}
	p := NewPlanner(graph)
	blocked := Pairs{}
	blocked.Add("b", "d")
	p.Restrict(blocked, nil)
	if p.swapPair([]string{"a", "b"}, []string{"c", "d"}, nil) {
		t.Fatal("swap placed b and d together")
	}
	p = NewPlanner(graph)
	blocked = Pairs{}
	blocked.Add("a", "d")
	p.Restrict(blocked, nil)
	if !p.swapPair([]string{"a", "b"}, []string{"c", "d"}, nil) {
		t.Fatal("departing person blocked a valid swap")
	}
}
