package service

import (
	"math"
	"strconv"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/affinity/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func liveGraphRows() (bson.D, bson.D) {
	users := rateRows(bson.M{}, bson.M{"userId": "admin-demo-test", "profileStatus": "public"}, bson.M{"userId": "private", "profileStatus": "private"},
		bson.M{"userId": "a", "profileStatus": "public"}, bson.M{"userId": " a ", "name": "Zoe Ann Lee Jane", "images": bson.A{" image "}, "profileStatus": " Public "},
		bson.M{"userId": "b", "initials": "abcd", "profileStatus": "friends only"},
		bson.M{"userId": "c", "profileStatus": "public"}, bson.M{"userId": "d", "profileStatus": "public"}, bson.M{"userId": "e", "profileStatus": "public"})
	edge := func(a, b string, v float64) bson.M { return bson.M{"leftUserId": a, "rightUserId": b, "edgeWeight": v} }
	edges := rateRows(edge("a", "a", 1), edge("a", "private", 1), edge("x", "b", 1), edge("b", "c", math.Inf(1)),
		bson.M{"leftUserId": "b", "rightUserId": "c", "edgeWeight": math.NaN(), "affinityScore": .6},
		edge("a", "b", .2), edge("b", "a", .1), edge("c", "d", 2))
	return users, edges
}

func TestLiveGraphViews(t *testing.T) {
	users, edges := liveGraphRows()
	query := func(view string, q GraphQuery) any {
		t.Helper()
		v, err := LiveGraph(t.Context(), testdb.Offline(t, users, edges).DB, nil, view, q)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	initial := query("initial", GraphQuery{Limit: new(1)}).(dto.InitialGraph)
	if initial.MemberCount != 5 || len(initial.Forests) != 1 || len(initial.Nodes) == 0 || len(initial.Edges) == 0 {
		t.Fatal(initial)
	}
	full := query("full", GraphQuery{}).(dto.Graph)
	if len(full.Nodes) != 5 || len(full.Edges) != 3 || full.Nodes[1].Initials != "ABC" || full.Nodes[0].Initials != "ZAL" || *full.Nodes[0].Image != "image" || full.Edges[0].ID != "a:b" || full.Edges[0].Weight != .2 || full.Edges[2].Weight != 1 {
		t.Fatal(full)
	}
	if n := query("neighborhood", GraphQuery{UserID: "b", Depth: 2}).(dto.GraphNeighborhood); len(n.Nodes) != 4 || len(n.Edges) != 3 {
		t.Fatal(n)
	}
	near := query("neighborhood", GraphQuery{UserID: " a "}).(dto.GraphNeighborhood)
	if len(near.Nodes) != 2 || len(near.Edges) != 1 || near.CenterUserID != "a" {
		t.Fatal(near)
	}
	for _, id := range []string{"e", "missing"} {
		if n := query("neighborhood", GraphQuery{Depth: 9, UserID: id}).(dto.GraphNeighborhood); len(n.Edges) != 0 || n.Depth != 3 {
			t.Fatal(n)
		}
	}
	m := query("meta", GraphQuery{}).(dto.GraphMeta)
	if m.ComponentCount != 2 || m.IsolatedCount != 1 || m.LinkCount != 3 || m.MemberCount != 5 {
		t.Fatal(m)
	}
	p := query("forests", GraphQuery{Limit: new(1)}).(dto.GraphForests)
	if len(p.Forests) != 1 || p.Forests[0].RepresentativeUserID != "c" || p.Forests[0].WeightedDegree != 1.8 {
		t.Fatal(p)
	}
	tile := query("tiles", GraphQuery{ComponentID: " c0 ", LayoutVersion: " v "}).(dto.GraphTile)
	if tile.NodeCount != 4 || tile.EdgeCount != 3 || tile.LayoutVersion != "v" || *tile.Nodes[2].Centrality != 1 {
		t.Fatal(tile)
	}
	if tile := query("tiles", GraphQuery{Z: 1, X: 1, Y: 0}).(dto.GraphTile); tile.NodeCount >= 5 {
		t.Fatal(tile)
	}
	for _, f := range []float64{math.NaN(), math.Inf(-1)} {
		if lo, hi := (GraphQuery{MinWeight: &f, MaxWeight: &f}).weightRange(); lo != 0 || hi != 1 {
			t.Fatal(lo, hi)
		}
	}
	filtered := query("full", GraphQuery{MinWeight: new(.8), MaxWeight: new(.3)}).(dto.Graph)
	if len(filtered.Edges) != 1 || filtered.Edges[0].Weight != .6 {
		t.Fatal(filtered)
	}
}

func TestGraphCursorErrors(t *testing.T) {
	users, _ := liveGraphRows()
	fail := testdb.Failure()
	broken := bson.D{{Key: "ok", Value: 1}, {Key: "cursor", Value: bson.M{"id": int64(1), "ns": "test.users", "firstBatch": bson.A{}}}}
	for _, steps := range [][]bson.D{{fail}, {rateRows(bson.M{"userId": bson.A{}})}, {broken, fail, testdb.Written(1)}, {users, fail}, {users, rateRows(bson.M{"edgeWeight": "unknown"})}, {users, broken, fail, testdb.Written(1)}} {
		if v, err := LiveGraph(t.Context(), testdb.Offline(t, steps...).DB, nil, "full", GraphQuery{}); err == nil || v != nil {
			t.Fatal(v, err)
		}
	}
}

func TestComponentRankingAndTileLimits(t *testing.T) {
	g := graphSnapshot{byID: map[string]int{}}
	for i := range nodeBudget + 1 {
		id := strconv.Itoa(i)
		g.nodes = append(g.nodes, dto.GraphNode{ID: id})
		g.byID[id] = i
	}
	for i := range 102 {
		for j := 0; j < i; j++ {
			g.edges = append(g.edges, dto.GraphEdge{Source: strconv.Itoa(i), Target: strconv.Itoa(j), Weight: .5})
		}
	}
	l := g.components()
	tile := g.tile(GraphQuery{}, l)
	if !tile.Truncated || tile.NodeCount != nodeBudget+1 || len(tile.Nodes) != nodeBudget || tile.EdgeCount != edgeBudget {
		t.Fatal(tile.NodeCount, tile.EdgeCount)
	}
	page := (GraphQuery{ForestLevel: 99}).page(len(l.parts), g.meta)
	if page.Limit != len(l.parts) || page.ForestLevel != 6 {
		t.Fatal(page)
	}
	g.edges = []dto.GraphEdge{{Source: "1", Target: "2", Weight: 1}, {Source: "0", Target: "1", Weight: 1}}
	g.nodes[2].Name = "A"
	g.nodes[1].Name = "Z"
	g.edges = append(g.edges, dto.GraphEdge{Source: "0", Target: "2", Weight: .1})
	l = g.components()
	if l.parts[0].representative != 1 {
		t.Fatal(l.parts[0])
	}
	g.edges[2].Weight = 1
	g.nodes[0].Name = "Y"
	if p := g.components().parts[0]; p.representative != 2 {
		t.Fatal(p)
	}
	g.edges = nil
	l = g.components()
	if n := g.tile(GraphQuery{ComponentID: "c0"}, l).Nodes[0]; *n.Centrality != 0 {
		t.Fatal(n)
	}
}
