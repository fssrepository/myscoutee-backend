package service

import (
	"errors"
	"reflect"
	"strconv"
	"testing"
	"time"

	profiles "github.com/fssrepository/myscoutee-backend/go/domain/accounts/repository"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func graphUsers(n int) *profiles.ProfileStatistics {
	p := &profiles.ProfileStatistics{Names: map[string]string{}, GraphGenders: map[string]string{}}
	for i := range n {
		id := strconv.Itoa(i)
		p.Names[id] = "Name " + id
		p.GraphGenders[id] = []string{"female", "male"}[i%2]
	}
	return p
}
func scienceNetwork(n int) *network {
	return &network{users: graphUsers(n), nodes: map[string]int{}, positions: map[[2]int]int{}, ratings: map[string]genderScore{}}
}

func TestGraphHealthAndInsights(t *testing.T) {
	for _, tc := range []struct {
		nodes, reach, weak, cluster, bridges int64
		want                                 string
	}{
		{7, 90, 35, 38, 5, "cold"}, {8, 44, 35, 38, 5, "fragmented"}, {8, 90, 10, 38, 5, "closed"},
		{8, 90, 35, 70, 5, "cliques"}, {8, 90, 35, 38, 1, "bridge-risk"}, {8, 90, 35, 38, 5, "healthy"},
	} {
		if got := graphInsight(tc.nodes, tc.reach, tc.weak, tc.cluster, tc.bridges); got != "stats.graph.insight."+tc.want {
			t.Fatal(got)
		}
	}
	now := time.Now()
	empty, err := RefreshGraph(t.Context(), nil, graphUsers(0), nil, now, "Group")
	if err != nil || empty.Label != "stats.graph.health.risk" || len(empty.Daily) != 14 {
		t.Fatal(empty, err)
	}
	for _, tc := range []struct {
		extra bool
		want  string
	}{{false, "watch"}, {true, "good"}} {
		edges := []bson.M{}
		for _, pair := range [][2]string{{"0", "1"}, {"1", "2"}, {"2", "0"}} {
			edges = append(edges, bson.M{"leftUserId": pair[0], "rightUserId": pair[1], "edgeWeight": .8, "evidence": bson.M{"metCount": 2}})
		}
		if tc.extra {
			edges = append(edges, bson.M{"leftUserId": "2", "rightUserId": "3", "edgeWeight": .2})
		}
		db := testdb.Offline(t, rateRows(edges...), rateRows(), rateRows())
		result, err := RefreshGraph(t.Context(), db.DB, graphUsers(4), nil, now, "Group")
		if err != nil || result.Label != "stats.graph.health."+tc.want || result.Metrics["edges"] != int64(len(edges)) || result.Metrics["reachability-2-hop"] != 100 {
			t.Fatal(result.Health, result.Metrics, err)
		}
	}
}

func TestGraphEvidenceAndDates(t *testing.T) {
	ctx := t.Context()
	g := scienceNetwork(7)
	if g.user("") != -1 {
		t.Fatal("empty user")
	}
	for _, p := range [][2]string{{"0", ""}, {"other", "1"}, {"2", "other"}, {"1", "1"}} {
		g.add(p[0], p[1], 1, 1, false, false, "")
	}
	g.add("0", "1", .5, 1, false, false, metAt)
	g.add("1", "0", .3, 1, false, false, "2025-01-01T10:00:00Z")
	g.add("0", "1", .2, 1, false, false, "2025-01-03T10:00:00Z")
	if len(g.links) != 1 || !g.links[0].recurring || g.links[0].first != "2025-01-01T10:00:00Z" || g.links[0].weight != .5 {
		t.Fatal(g.links)
	}
	g.add("0", "1", .2, 1, false, false, "")
	g.rating("unknown", "0", 1)
	g.rating("0", "missing", 1)
	members := []bson.M{{}, {"userId": "1", "status": "invited", "invitedByUserId": "2"}}
	for i := range 61 {
		stamp := []string{"", metAt, "2025-01-01T10:00:00Z", metAt}[i%4]
		members = append(members, bson.M{"userId": strconv.Itoa(i % 5), "ownerId": "e", "status": "accepted", "metAtIso": stamp})
	}
	votes := []bson.M{
		{"ownerUserId": "0", "relatedUserId": "1", "scoreGiven": 8, "mutuallyRated": true, "bridgeUserId": "0"},
		{"ownerUserId": "0", "relatedUserId": "2", "met": true, "bridgeUserId": "2"},
		{"ownerUserId": "4", "relatedUserId": "3", "socialContext": "inside-network", "secondaryRelatedUserId": "2", "bridgeUserId": "1"},
		{"ownerUserId": "2", "relatedUserId": "3", "socialContext": "outside-network", "secondaryRelatedUserId": "4", "bridgeCount": 2},
		{"ownerUserId": "2", "relatedUserId": "1"}, {"ownerUserId": "5", "relatedUserId": "6", "socialContext": "met"},
	}
	evidence := rateRows(bson.M{"leftUserId": "0", "rightUserId": "3", "evidence": bson.M{"pairOutsideNetworkCount": 3}})
	db := testdb.Offline(t, evidence, rateRows(votes...), rateRows(members...))
	if err := g.load(ctx, db.DB); err != nil || len(g.links) != 11 || g.ratings["female-to-male-avg-tenths"].sum != 8 {
		t.Fatal(g.links, g.ratings, err)
	}
	today := time.Date(2025, 1, 3, 12, 0, 0, 0, time.UTC)
	g.links = append(g.links, link{last: metAt}, link{first: metAt, last: metAt, recurring: true}, link{first: "2024-01-01T00:00:00Z", last: "2024-01-01T00:00:00Z", recurring: true}, link{first: "2099-01-01T00:00:00Z", last: "2099-01-01T00:00:00Z", recurring: true})
	daily := g.activity(today, map[string]map[string]int64{"2025-01-02": {"saved": 1}}, 1, 2, 3)
	if daily["2025-01-02"]["saved"] != 1 || daily["2025-01-03"]["recurringEdges"] == 0 {
		t.Fatal(daily)
	}
}

func TestGraphLoadErrors(t *testing.T) {
	ctx := t.Context()
	if _, err := RefreshGraph(ctx, testdb.Offline(t, testdb.Failure()).DB, graphUsers(1), nil, time.Now(), ""); err == nil {
		t.Fatal("graph read failed")
	}
	broken := bson.D{{Key: "ok", Value: 1}, {Key: "cursor", Value: bson.M{"id": int64(1), "ns": "test.userRates", "firstBatch": bson.A{}}}}
	if err := scienceNetwork(2).load(ctx, testdb.Offline(t, broken, testdb.Failure(), testdb.Written(1)).DB); err == nil {
		t.Fatal("cursor failure lost")
	}
	reg := bson.NewRegistry()
	want := errors.New("bad edge")
	reg.RegisterTypeDecoder(reflect.TypeFor[bson.M](), bson.ValueDecoderFunc(func(bson.DecodeContext, bson.ValueReader, reflect.Value) error { return want }))
	db := testdb.Offline(t, rateRows(bson.M{})).DB.Client().Database("test", options.Database().SetRegistry(reg))
	if err := scienceNetwork(2).load(ctx, db); !errors.Is(err, want) {
		t.Fatal(err)
	}
}

func TestGraphBridgeLimitAndReach(t *testing.T) {
	g := scienceNetwork(260)
	for i := range 259 {
		g.add(strconv.Itoa(i), strconv.Itoa(i+1), .5, 1, false, false, "")
	}
	adjacency := g.adjacency()
	labels := g.communities(adjacency)
	if len(labels) != 260 {
		t.Fatal(len(labels))
	}
	for i := range labels {
		labels[i] = i
	}
	bridges, clustering, reach := g.structure(adjacency, labels)
	if len(bridges) != 8 || clustering != 0 || reach != 2 {
		t.Fatal(bridges, clustering, reach)
	}
}

func TestCommunityScoreOrder(t *testing.T) {
	g := scienceNetwork(3)
	g.add("0", "2", .5, 1, false, false, "")
	g.add("0", "1", .5, 1, false, false, "")
	small, large := g.nodes["1"], g.nodes["2"]
	for _, tc := range []struct {
		label, best int
		score       float64
		want        bool
	}{
		{small, large, .5, true},
		{large, small, .5, false},
		{large, small, .6, true},
		{small, large, .4, false},
	} {
		if g.preferCommunity(tc.label, tc.score, tc.best, .5) != tc.want {
			t.Fatal(tc)
		}
	}
	for _, label := range g.communities(g.adjacency()) {
		if label != small {
			t.Fatalf("expected community 1, got %s", g.ids[label])
		}
	}
}
