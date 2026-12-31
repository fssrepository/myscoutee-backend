package service

import (
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"slices"
	"testing"
)

func TestRelevantGraphAndViewerWeights(t *testing.T) {
	ctx := t.Context()
	rows := rateRows(
		bson.M{"leftUserId": "a", "rightUserId": "b", "edgeWeight": .7},
		bson.M{"leftUserId": "b", "rightUserId": "a", "edgeWeight": .2},
		bson.M{"leftUserId": "a", "rightUserId": "c", "affinityScore": 2},
		bson.M{"leftUserId": "a", "rightUserId": "d"},
		bson.M{"leftUserId": "a", "rightUserId": "a", "edgeWeight": 1},
		bson.M{"leftUserId": "a", "edgeWeight": 1}, bson.M{"rightUserId": "a", "edgeWeight": 1})
	db := testdb.Offline(t, testdb.Failure(), testdb.Failure(), rows, rows)
	if _, err := RelevantGraph(ctx, db.DB, nil); err == nil {
		t.Fatal("missing graph read error")
	}
	if _, err := ViewerWeights(ctx, db.DB, "a"); err == nil {
		t.Fatal("missing weight read error")
	}
	g, err := RelevantGraph(ctx, db.DB, []string{"a", "z"})
	if err != nil || len(g.Edges) != 2 || !slices.Contains(g.Users, "z") {
		t.Fatal(g, err)
	}
	weights, err := ViewerWeights(ctx, db.DB, "a")
	if err != nil || len(weights) != 2 || weights["b"] != .7 || weights["c"] != 1 {
		t.Fatal(weights, err)
	}
}

func TestCampaignGraph(t *testing.T) {
	ctx := t.Context()
	fail, none := testdb.Failure(), rateRows()
	ids := []string{"c"}
	if got, err := CampaignGraphs(ctx, nil, nil); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
	if got, err := CampaignGraphs(ctx, testdb.Offline(t, none).DB, ids); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
	makeRate := func(mode, a, b string, score float64) bson.M {
		return bson.M{"mode": mode, "ownerUserId": a, "relatedUserId": b, "campaignId": "c", "affinityScore": score, "mutuallyRated": true}
	}
	rows := rateRows(makeRate("single", "a", "b", .6), makeRate("single", "b", "a", .2), makeRate("single", "a", "a", 1),
		makeRate("other", "a", "b", 1), makeRate("single", "a", "c", 0), bson.M{"aggregated": true, "campaignId": "c"})
	steps := []bson.D{rows, rateRows(bson.M{"userId": "a"}), none, none}
	for i := range steps {
		db := testdb.Offline(t, append(slices.Clone(steps[:i]), fail)...)
		if _, err := CampaignGraphs(ctx, db.DB, ids); err == nil || len(db.Commands) != i+1 {
			t.Fatal(i, err, len(db.Commands))
		}
	}
	graphs, err := CampaignGraphs(ctx, testdb.Offline(t, steps...).DB, ids)
	if err != nil || len(graphs["c"].Edges) != 1 {
		t.Fatal(err, graphs)
	}
	checkScore(t, graphs["c"].Edges[0].Weight, .63)
	var ev affinityEvidence
	ev.add(bson.M{"affinityScore": 1, "evidenceConfidence": 0})
	ev.add(bson.M{"affinityScore": 1})
	if ev.strongest != 0 {
		t.Fatal(ev)
	}
}

func TestCampaignSummariesAndEdges(t *testing.T) {
	ctx := t.Context()
	fail, none := testdb.Failure(), rateRows()
	key := pairKey{"a", "b"}
	pair, a, b := ratePair("a", "b"), rateSingle("a", "b"), rateSingle("b", "a")
	a["campaignId"], a["met"], a["eventName"] = "camp", true, "Latest"
	b["campaignId"], b["scoreGiven"], b["updatedDate"] = "camp", 6, "2024"
	extra := rateSingle("a", "b")
	extra["scoreGiven"], extra["scoreReceived"] = 0, 2
	evidence := []bson.M{a, b, pair, extra}
	avg := campaignAverage(key, evidence)
	if avg["scoreGiven"] != 8. || avg["scoreReceived"] != 4. || avg["met"] != true || avg["eventName"] != "Latest" {
		t.Fatal(avg)
	}
	if _, err := campaignProjections(ctx, testdb.Offline(t, fail).DB, map[pairKey][]bson.M{key: evidence}); err == nil {
		t.Fatal("missing scoring error")
	}
	if err := backfillCampaignRatings(ctx, testdb.Offline(t, rateRows(bson.M{"rate": a}), none, fail).DB); err == nil {
		t.Fatal("old summary ignored")
	}
	if err := writeRatingEdges(ctx, testdb.Offline(t, fail).DB, map[pairKey][]bson.M{key: {a}}); err == nil {
		t.Fatal("missing rule error")
	}
	if err := writeRatingEdges(ctx, testdb.Offline(t, none, none, none, fail).DB, map[pairKey][]bson.M{key: {pair}}); err == nil {
		t.Fatal("missing summary error")
	}
	db := ratingDB(t, rateRows(evidence...))
	changes := []bson.M{{"aggregated": true}, {}, {"mode": "single"}, pair, a}
	if err := recomputeRatingEdges(ctx, db.DB, changes); err != nil {
		t.Fatal(err)
	}
	last := db.Commands[len(db.Commands)-1]
	if last.Lookup("update").StringValue() != "userAffinityEdges" || last.Lookup("updates", "0", "q", "pairKey").StringValue() != "a:b" || last.Lookup("updates", "0", "u", "$set", "edgeWeight").Double() <= 0 {
		t.Fatal(last)
	}
	db = ratingDB(t)
	if err := writeRatingEdges(ctx, db.DB, map[pairKey][]bson.M{key: nil}); err != nil {
		t.Fatal(err)
	}
	if db.Commands[len(db.Commands)-1].Lookup("delete").StringValue() != "userAffinityEdges" {
		t.Fatal("stale edge retained")
	}
}

func TestInsideNetworkEvidence(t *testing.T) {
	ev := affinityEvidence{counts: map[string]int32{}}
	ev.add(bson.M{"mode": "pair", "socialContext": "separated-friends", "affinityScore": .8})
	checkScore(t, ev.strongest, .56)
	if ev.counts["pairInsideNetworkCount"] != 1 {
		t.Fatal(ev)
	}
}
