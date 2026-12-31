package service

import (
	"context"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/domain/affinity/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	jobs "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/service"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestGraphIndexAndPublicationOrder(t *testing.T) {
	ctx := t.Context()
	ok, fail := testdb.Written(1), testdb.Failure()
	users, edges := liveGraphRows()
	for i := range 5 {
		steps := []bson.D{ok, ok, ok, ok}
		if i < 4 {
			steps[i] = fail
		}
		db := testdb.Offline(t, steps...)
		if err := EnsureGraphIndexes(ctx, db.DB); (err != nil) != (i < 4) || len(db.Commands) != min(i+1, 4) {
			t.Fatal(i, err, len(db.Commands))
		}
	}
	for i := range 7 {
		steps := []bson.D{users, edges, ok, ok, ok, ok}
		if i < len(steps) {
			steps[i] = fail
		}
		db := testdb.Offline(t, steps...)
		result, err := QueryGraph(ctx, db.DB, new("group"), "rebuild", GraphQuery{})
		if (err != nil) != (i < len(steps)) || len(db.Commands) != min(i+1, len(steps)) {
			t.Fatal(i, err, len(db.Commands))
		}
		if err != nil {
			continue
		}
		m := result.(dto.GraphMeta)
		if !m.Materialized || m.MemberCount != 5 || m.LinkCount != 3 || m.IsolatedCount != 1 {
			t.Fatal(m)
		}
		for j, c := range []string{nodeCollection, edgeCollection, forestCollection, layoutCollection} {
			cmd := db.Commands[j+2]
			if cmd.Lookup("insert").StringValue() != c || cmd.Lookup("documents", "0", "layoutVersion").StringValue() != m.LayoutVersion {
				t.Fatal(cmd)
			}
		}
		for j, want := range []int64{2, 1, 0} {
			if got := db.Commands[3].Lookup("documents", strconv.Itoa(j), "lodLevel").AsInt64(); got != want {
				t.Fatal(j, got)
			}
		}
	}
	db := testdb.Offline(t, rateRows(), ok)
	if m, err := RebuildGraph(ctx, db.DB, nil); err != nil || m.MemberCount != 0 || db.Commands[1].Lookup("insert").StringValue() != layoutCollection {
		t.Fatal(m, err)
	}
}

func TestStoredGraphQueries(t *testing.T) {
	ctx := t.Context()
	none, fail := rateRows(), testdb.Failure()
	layout := rateRows(bson.M{"layoutVersion": "v", "componentCount": 4, "generatedAtIso": metAt})
	query := func(view string, q GraphQuery, steps ...bson.D) any {
		t.Helper()
		db := testdb.Offline(t, steps...)
		v, err := QueryGraph(ctx, db.DB, nil, view, q)
		if err != nil || len(db.Commands) != len(steps) {
			t.Fatal(view, v, err, len(db.Commands))
		}
		return v
	}
	if m := query("meta", GraphQuery{}, rateRows(bson.M{"layoutVersion": "v"})).(*dto.GraphMeta); m.GeneratedAtIso == "" || !m.Materialized || m.Source != "materialized" {
		t.Fatal(m)
	}
	for _, rows := range []bson.D{none, rateRows(bson.M{"layoutVersion": " "})} {
		if m := query("meta", GraphQuery{}, rows, none).(dto.GraphMeta); m.Materialized || m.Source != "http" {
			t.Fatal(m)
		}
	}
	for _, q := range []GraphQuery{{MinWeight: new(.1)}, {MaxWeight: new(.9)}} {
		if m := query("meta", q, none).(dto.GraphMeta); m.Materialized {
			t.Fatal(m)
		}
	}
	if v := query("full", GraphQuery{}, none).(dto.Graph); len(v.Nodes) != 0 {
		t.Fatal(v)
	}
	initial := query("initial", GraphQuery{}, layout, rateRows(bson.M{"componentId": "c0"}), none).(dto.InitialGraph)
	if initial.LayoutVersion != "v" || initial.ForestCount != 4 || len(initial.Forests) != 1 || len(initial.Nodes) != 0 {
		t.Fatal(initial)
	}
	for _, steps := range [][]bson.D{{layout, fail}, {layout, none, fail}} {
		if _, err := QueryGraph(ctx, testdb.Offline(t, steps...).DB, nil, "initial", GraphQuery{}); err == nil {
			t.Fatal("partial initial graph")
		}
	}
	p := query("forests", GraphQuery{Limit: new(2), Offset: 3}, layout, rateRows(bson.M{"componentId": "c2"})).(dto.GraphForests)
	if len(p.Forests) != 1 || p.Forests[0].ComponentID != "c2" || p.ForestCount != 4 {
		t.Fatal(p)
	}
	if p := query("forests", GraphQuery{Offset: 4}, layout).(dto.GraphForests); len(p.Forests) != 0 {
		t.Fatal(p)
	}
	if v := query("tiles", GraphQuery{}, layout, none).(dto.GraphTile); v.Truncated || v.NodeCount != 0 {
		t.Fatal(v)
	}
	if _, err := QueryGraph(ctx, testdb.Offline(t, fail).DB, nil, "meta", GraphQuery{}); err == nil {
		t.Fatal("missing layout error")
	}
	if _, err := QueryGraph(ctx, testdb.Offline(t, layout, fail).DB, nil, "forests", GraphQuery{}); err == nil {
		t.Fatal("missing forests error")
	}
}

func TestStoredGraphTileLimits(t *testing.T) {
	layout := rateRows(bson.M{"layoutVersion": "v", "nodeRenderBudget": 2, "edgeRenderBudget": 1})
	a, b := bson.M{"userId": "a", "name": "Ann Bee"}, bson.M{"userId": "b", "image": "pic"}
	nodes, more := rateRows(a, b), rateRows(a, b, bson.M{"userId": "c"})
	edge := bson.M{"sourceUserId": "a", "targetUserId": "b", "weight": .9}
	fail := testdb.Failure()
	for _, steps := range [][]bson.D{{fail}, {more, fail}, {nodes, fail}, {nodes, rateRows(bson.M{"weight": "bad"})}} {
		if _, err := storedTile(t.Context(), testdb.Offline(t, steps...).DB, dto.GraphMeta{NodeRenderBudget: 2, EdgeRenderBudget: 1}, GraphQuery{}); err == nil {
			t.Fatal(steps)
		}
	}
	if v, err := storedTile(t.Context(), testdb.Offline(t, nodes, rateRows(edge)).DB, dto.GraphMeta{NodeRenderBudget: 2, EdgeRenderBudget: 1}, GraphQuery{}); err != nil || v.Truncated || v.EdgeCount != 1 {
		t.Fatal(v, err)
	}
	db := testdb.Offline(t, layout, more, rateRows(bson.M{"n": 7}), rateRows(edge, edge))
	result, err := QueryGraph(t.Context(), db.DB, nil, "tiles", GraphQuery{ComponentID: " c1 ", LayoutVersion: " v "})
	if err != nil {
		t.Fatal(err)
	}
	v := result.(dto.GraphTile)
	if !v.Truncated || v.NodeCount != 7 || v.EdgeCount != 1 || len(v.Nodes) != 2 || v.Nodes[0].Initials != "AB" || *v.Nodes[0].Image != "" || *v.Nodes[1].Image != "pic" || v.Edges[0].Weight != .9 {
		t.Fatal(v)
	}
	if db.Commands[0].Lookup("filter", "layoutVersion").StringValue() != "v" || db.Commands[1].Lookup("filter", "componentId").StringValue() != "c1" || db.Commands[3].Lookup("filter", "componentId").StringValue() != "c1" {
		t.Fatal(db.Commands)
	}
}

func TestLayoutJob(t *testing.T) {
	t.Setenv("ADMIN_STATS_ENABLED", "false")
	cfg := affinityRuleRow(layoutRule)
	rule, saved, none, fail := rateRows(cfg), savedRule(cfg), rateRows(), testdb.Failure()
	for _, tc := range []struct {
		name  string
		steps []bson.D
		fail  bool
	}{
		{"labels", nil, true}, {"begin", []bson.D{fail}, true}, {"not due", []bson.D{none}, false},
		{"rebuild", []bson.D{rule, rule, saved, fail, saved}, true},
		{"done", []bson.D{rule, rule, saved, none, testdb.Written(1), saved}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			job := jobs.JobRule{Registry: &jobs.NotificationRuleRegistry{DB: db.DB}, Key: layoutRule}
			if err := runLayout(t.Context(), job, affinityLabels(tc.name == "labels")); (err != nil) != tc.fail || len(db.Commands) != len(tc.steps) {
				t.Fatal(err, len(db.Commands))
			}
		})
	}
}

func TestLayoutPolling(t *testing.T) {
	for _, delay := range []string{"", "0", "40", "50"} {
		t.Setenv("ADMIN_AFFINITY_GRAPH_LAYOUT_WORKER_CHECK_DELAY_MS", delay)
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			rule := rateRows(affinityRuleRow(layoutRule))
			db := testdb.Offline(t, testdb.Failure(), rule, rateRows())
			if delay == "" {
				cancel()
			}
			StartGraphLayout(ctx, &jobs.NotificationRuleRegistry{DB: db.DB}, affinityLabels(delay == "50"))
			time.Sleep(60 * time.Millisecond)
			synctest.Wait()
			cancel()
			synctest.Wait()
			if want := map[string]int{"": 0, "0": 1, "40": 3, "50": 2}[delay]; len(db.Commands) != want {
				t.Fatal(delay, len(db.Commands))
			}
		})
	}
}
