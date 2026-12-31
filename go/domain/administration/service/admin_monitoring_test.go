package service

import (
	"math"
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestMonitoringState(t *testing.T) {
	for n, want := range map[int64]string{999: "999", 1234: "1.2k", 12345: "12k", 1234567: "1.2M"} {
		if compact(n) != want {
			t.Fatal(n, compact(n))
		}
	}
	db := testdb.Offline(t, testdb.Failure(), testdb.Rows("adminMonitoring"), testdb.Rows("adminMonitoring", bson.M{"generatedAtIso": " now ", "source": "stream", "alertCounters": bson.M{"users": 2}, "nodeCounters": bson.M{"queues.recompute.pending": 5}}))
	if _, err := MonitoringState(t.Context(), db.DB, nil, ""); err == nil {
		t.Fatal("read")
	}
	state, err := MonitoringState(t.Context(), db.DB, nil, "unknown")
	if err != nil || len(state.Categories) != 8 || state.Health != "ok" || state.GeneratedAtIso == "" || db.Commands[1].Lookup("filter", "monitoringKey").StringValue() != "global" {
		t.Fatal(err, state.Health)
	}
	state, err = MonitoringState(t.Context(), db.DB, new("group"), " Delivery ")
	if err != nil || state.GeneratedAtIso != "now" || state.Health != "alert" || len(state.Categories) != 1 || state.Categories[0].Key != "notifications" || state.FilterCounts["watch"] != 4 || db.Commands[2].Lookup("filter", "monitoringKey").StringValue() != "group" {
		t.Fatal(err, state.FilterCounts)
	}
	s := monitoringSnapshot{Events: map[string]int64{"profile.deleted": 3}}
	watch := s.state("watch")
	if watch.Health != "watch" || len(watch.Categories) != 1 || watch.Categories[0].Total != 3 || watch.Categories[0].Key != "users" {
		t.Fatal(watch)
	}
}

func TestRefreshQueues(t *testing.T) {
	fail, w := testdb.Failure(), testdb.Written(1)
	rules := testdb.Rows("notificationRuleConfigs", bson.M{"runState": bson.M{"currentStatus": "FAILED"}}, bson.M{"runState": bson.M{"lastRunStatus": "Missed"}}, bson.M{})
	queue := testdb.Rows("affinityRecomputeTasks", bson.M{"_id": "failed", "n": 2})
	sent := testdb.Rows("notificationOutbox", bson.M{"_id": "sent", "n": 3})
	partial := bson.D{{Key: "ok", Value: 1}, {Key: "cursor", Value: bson.M{"id": int64(9), "ns": "test.jobs", "firstBatch": bson.A{}}}}
	s := monitoringSnapshot{}
	for _, steps := range [][]bson.D{{fail}, {partial, fail, w}, {rules, fail}, {rules, partial, fail, w}} {
		if changed, err := s.refreshQueues(t.Context(), testdb.Offline(t, steps...).DB, nil); err == nil || changed || s.Nodes != nil {
			t.Fatal(changed, err, s.Nodes)
		}
	}
	for i := range 3 {
		db := testdb.Offline(t, rules, queue, sent)
		if i == 2 {
			s.Nodes["queues.rules.failed"] = 0
		}
		if changed, err := s.refreshQueues(t.Context(), db.DB, new("g")); err != nil || changed != (i != 1) || s.Nodes["queues.rules.failed"] != 2 || s.Nodes["queues.outbox.sent"] != 3 {
			t.Fatal(i, err, s.Nodes)
		}
	}
	s.Events = map[string]int64{"timeout": 3, "error": 4, "updated": 8, "missed": -1}
	s.Nodes["queues.rules.failed"] = math.MaxInt64
	db := testdb.Offline(t, w)
	if err := s.syncProfiles(t.Context(), db.DB, nil); err != nil {
		t.Fatal(err)
	}
	fields := db.Commands[0].Lookup("updates", "0", "u", "0", "$set", "activities", "$mergeObjects", "1").Document()
	if fields.Lookup("adminJobs").AsInt64() != math.MaxInt32 || fields.Lookup("adminMetrics").AsInt64() != 9 {
		t.Fatal(fields)
	}
}

func TestStatsDashboard(t *testing.T) {
	label := func(string) string { return "{public}/{friends}/{gameOff}" }
	db := testdb.Offline(t, testdb.Failure(), testdb.Rows("adminStats"), testdb.Rows("adminStats", bson.M{"healthScore": 60}))
	if _, err := StatsDashboard(t.Context(), db.DB, nil, label); err == nil {
		t.Fatal("stats")
	}
	for _, want := range []int64{100, 60} {
		got, err := StatsDashboard(t.Context(), db.DB, nil, label)
		if err != nil || got.HealthScore != want || len(got.Timeline) != 14 || got.GeneratedAtIso == "" {
			t.Fatal(got.HealthScore, err)
		}
	}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	s := statsSnapshot{GeneratedAtIso: "stamp", GraphHealthScore: new(int64(105)), GraphMetrics: map[string]int64{"female-to-male-avg-tenths": 13, "users": 1260, "edges": 1560000}, GraphSignals: map[string]int64{"clustering": 4}, Attention: map[string]int64{"f": 1},
		ActiveProfileUsers: map[string]string{"a": "", "b": "", "c": "", "d": ""}, ActiveUsers: map[string]string{"a": "bad", "b": "2025-12-01T00:00:00Z", "c": "2025-12-02T00:00:00Z", "d": "2025-12-25T00:00:00Z"}, UserActivityCounts: map[string]int64{"a": 2}, ProfileVisibilityCounts: map[string]int64{"public": 3, "friends only": 1}, TopCities: map[string]int64{"New York": 4, "Vienna": 4, "Tokyo": 2}}
	got := s.dashboard(now, label)
	if got.GeneratedAtIso != "stamp" || *got.Kpis[0].Caption != "3/1/0" || got.Kpis[3].Value != 1 || got.Kpis[4].Value != 1 || got.Kpis[8].Tone != "red" || got.TopCities[0].Key != "new-york" || got.Timeline[0].DateKey != "2025-12-19" {
		t.Fatal(got.Kpis)
	}
	if got.Graph.HealthScore != 100 || got.Graph.Metrics[1].ValueLabel != "1.3k" || got.Graph.Metrics[2].ValueLabel != "1.6M" || got.Graph.Metrics[8].ValueLabel != "1.3" || len(got.Graph.Signals) != 8 {
		t.Fatal(got.Graph)
	}
	if medianDays(map[string]int64{"a": 7, "b": 4}) != 6 || medianDays(map[string]int64{"a": 8, "b": 3, "c": 1}) != 3 {
		t.Fatal("median")
	}
}

func TestSignalProjectionInputs(t *testing.T) {
	for _, s := range []ProjectionSignal{{}, {"events", nil}, {"events", map[string]int64{"OTHER": 1}}, {"notifications", map[string]int64{"DERIVED": 0}}} {
		if err := SignalProjectionInputs(t.Context(), nil, s); err == nil {
			t.Fatal(s)
		}
	}
	db := testdb.Offline(t, testdb.Failure())
	signal := ProjectionSignal{"affinity", map[string]int64{"DERIVED": 1, "QUEUES": 2}}
	if err := SignalProjectionInputs(t.Context(), db.DB, signal); err == nil || len(db.Commands) != 1 {
		t.Fatal(err)
	}
}
