package service

import (
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"slices"
	"testing"
	"time"
)

func TestDerivedScoreConflicts(t *testing.T) {
	rows := []bson.M{{"_id": "a", "key": "a", "updatedDate": "old"}, {"_id": "b", "key": "b", "affinity": 1.}, {"_id": "c", "key": "c", "affinity": 1., "boost": 2.}}
	eval := func(bson.M) (float64, float64) { return 1, 2 }
	for _, tc := range []struct {
		steps []bson.D
		fail  bool
		want  []string
	}{
		{[]bson.D{testdb.Failure()}, true, nil}, {[]bson.D{testdb.Written(2)}, false, nil},
		{[]bson.D{testdb.Written(1), testdb.Failure()}, true, nil},
		{[]bson.D{testdb.Written(1), rateRows(bson.M{"_id": "a", "updatedDate": "new"}, bson.M{"_id": "b"})}, false, []string{"a"}},
	} {
		db := testdb.Offline(t, tc.steps...)
		m := maintenance{db: db.DB}
		ids, err := m.updateScores(t.Context(), "events", "key", rows, eval)
		if (err != nil) != tc.fail || !slices.Equal(ids, tc.want) || len(db.Commands) != len(tc.steps) {
			t.Fatal(ids, err)
		}
		if db.Commands[0].Lookup("updates", "0", "q", "updatedDate").StringValue() != "old" || db.Commands[0].Lookup("updates", "0", "u", "$set", "updatedDate").Type != 0 {
			t.Fatal(db.Commands)
		}
	}
}

func TestMaintainEventsAndAssets(t *testing.T) {
	ctx := t.Context()
	fail, none, ok := testdb.Failure(), rateRows(), testdb.Written(1)
	event := rateRows(bson.M{"_id": "e", "sourceId": "e", "creatorUserId": "u", "title": "Walk"})
	members := rateRows(bson.M{"ownerId": "e", "userId": "v"})
	user := rateRows(bson.M{"userId": "u", "affinity": 5.})
	asset := rateRows(bson.M{"_id": "a", "assetId": "a", "ownerUserId": "u", "title": "Boat"})
	var m maintenance
	if _, err := m.events(ctx, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := m.assets(ctx, nil, nil); err != nil {
		t.Fatal(err)
	}
	scores := map[string]participantScore{"u": {affinity: 10}}
	for _, tc := range []struct {
		steps        []bson.D
		cached, fail bool
	}{
		{[]bson.D{fail}, false, true}, {[]bson.D{none}, false, false}, {[]bson.D{event, fail}, false, true},
		{[]bson.D{event, members, fail}, false, true}, {[]bson.D{event, members, user, none, ok}, false, false}, {[]bson.D{event, members, ok}, true, false},
	} {
		var cache map[string]participantScore
		if tc.cached {
			cache = scores
		}
		db := testdb.Offline(t, tc.steps...)
		m.db = db.DB
		if ids, err := m.events(ctx, []string{"e"}, cache); (err != nil) != tc.fail || len(ids) != 0 || len(db.Commands) != len(tc.steps) {
			t.Fatal(ids, err, len(db.Commands))
		}
	}
	for _, tc := range []struct {
		steps        []bson.D
		cached, fail bool
	}{
		{[]bson.D{fail}, false, true}, {[]bson.D{none}, false, false}, {[]bson.D{asset, fail}, false, true},
		{[]bson.D{asset, user, ok}, false, false}, {[]bson.D{asset, ok}, true, false},
	} {
		var cache map[string]participantScore
		if tc.cached {
			cache = scores
		}
		db := testdb.Offline(t, tc.steps...)
		m.db = db.DB
		if ids, err := m.assets(ctx, []string{"a"}, cache); (err != nil) != tc.fail || len(ids) != 0 || len(db.Commands) != len(tc.steps) {
			t.Fatal(ids, err, len(db.Commands))
		}
	}
}

func TestMaintainPeopleAndEvidence(t *testing.T) {
	ctx := t.Context()
	none, fail, ok := rateRows(), testdb.Failure(), testdb.Written(1)
	ids := []string{"a"}
	users := rateRows(scoringUser())
	unchanged := scoringUser()
	unchanged["affinity"] = userAffinity(unchanged, nil, nil)
	for _, tc := range []struct {
		steps     []bson.D
		all, fail bool
	}{
		{[]bson.D{fail}, false, true}, {[]bson.D{none, none}, false, false},
		{[]bson.D{users, none, fail}, false, true}, {[]bson.D{users, none, ok, fail}, false, true},
		{[]bson.D{rateRows(unchanged), none, none}, false, false}, {[]bson.D{users, none, ok, rateRows(rateSingle("a", "b"))}, true, false},
	} {
		db := ratingDB(t, tc.steps...)
		m := maintenance{db: db.DB, scope: bson.M{"$in": bson.A{"g"}}}
		if _, err := m.people(ctx, ids, tc.all); (err != nil) != tc.fail {
			t.Fatal(err, len(db.Commands))
		}
	}
	rates := []bson.M{rateSingle("a", "b"), rateSingle("b", "a"), rateSingle("b", "c"), rateSingle("a", "a"), rateSingle("", "b")}
	db := testdb.Offline(t, rateRows(rateSingle("c", "b")))
	if got, err := missingVotes(ctx, db.DB, rates, ids, false); err != nil || len(got) != 1 {
		t.Fatal(got, err)
	}
	if rows, err := missingVotes(ctx, testdb.Offline(t, none).DB, []bson.M{rateSingle("b", "a")}, ids, true); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	clauses, _ := db.Commands[0].Lookup("filter", "$or").Array().Values()
	if len(clauses) != 2 {
		t.Fatal(clauses)
	}
	row := rateSingle("a", "b")
	row["_id"] = "r"
	for _, tc := range []struct {
		all   bool
		steps []bson.D
	}{
		{true, []bson.D{fail}}, {false, []bson.D{fail}}, {false, []bson.D{none, none, none, none, fail}},
	} {
		m := maintenance{db: testdb.Offline(t, tc.steps...).DB}
		if err := m.rates(ctx, []bson.M{row}, ids, tc.all); err == nil {
			t.Fatal("missing error")
		}
	}
	row["affinityScore"] = row["affinityScore"].(float64) + affinityEpsilon/2
	db = ratingDB(t)
	if err := (maintenance{db: db.DB}).rates(ctx, []bson.M{row}, ids, false); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range db.Commands {
		if cmd.Lookup("update").Type != 0 && cmd.Lookup("update").StringValue() == "userRates" {
			t.Fatal("roundoff should not trigger a write")
		}
	}
}

func TestRecomputeMetrics(t *testing.T) {
	id := t.Name()
	t.Cleanup(func() { counters.Delete(metricsKey{true, id}) })
	m := recomputeCounters(true, &id)
	now := time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC)
	due := now.Add(time.Hour)
	m.wakeup(due, now, true)
	m.wakeup(due, now, false)
	m.wakeup(due, now, true)
	m.wakeup(due, due, false)
	m.wakeup(now, now, true)
	m.wakeup(due, now, true)
	m.wakeup(now, now, true)
	m.wakeup(time.Time{}, now, true)
	m.wakeup(time.Time{}, now, false)
	m.record(false, 2*time.Millisecond, time.Second, 0, nil, now)
	m.record(true, 4*time.Millisecond, time.Second, 3, []bson.M{
		{"availableAtIso": "2026-01-01T00:59:59Z", "createdDate": "2026-01-01T00:59:58Z"},
		{"availableAtIso": "bad", "updatedDate": "2026-01-01T01:00:00Z"},
	}, now)
	got := RecomputeMetrics(true, &id)
	for key, want := range map[string]int64{"avgTaskReadMs": 3, "avgDueToRunningMs": 1000, "avgEnqueueToRunningMs": 1000, "tasksLeased": 2, "emptyPasses": 1, "changeStreamTimerWakeups": 1, "changeStreamImmediateWakeups": 2, "changeStreamIgnoredEvents": 2} {
		if got[key] != want {
			t.Fatal(key, got)
		}
	}
}
