package service

import (
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"math"
	"slices"
	"testing"
)

func TestSignalBoundaries(t *testing.T) {
	cfg := newAffinityConfig(bson.M{"profileRules": bson.A{bson.M{}, bson.M{"field": "languages", "strategy": "other"}, bson.M{"field": "profileDetails", "strategy": "exact"}}})
	host := bson.M{"personalityTraits": bson.A{bson.M{}, bson.M{"id": "unknown"}, bson.M{"id": "Hi", "percent": 150}}}
	user := bson.M{"profileDetails": bson.A{bson.M{"rows": bson.A{bson.M{"value": "x"}}}}, "impressions": bson.M{"host": host}}
	var s signals
	cfg.compatibility(&s, user, user, nil, nil)
	s.add(math.Inf(1), 1)
	if s.weight != 0 || !math.IsNaN(harmonic(math.NaN())) || !math.IsNaN(sectionConfidence(host)) {
		t.Fatal(s)
	}
	traits := traitVector(user, "host.personalityTraits")
	if len(traits) != 1 || traits["hi"] != 1 || !math.IsNaN(traitCosine(traits, nil)) {
		t.Fatal(traits)
	}
	vals := map[string]bool{"a": true}
	if overlap(vals, vals, true) != 1 || !math.IsNaN(overlap(vals, nil, false)) {
		t.Fatal("exact or missing match")
	}
}

func TestReciprocalAndOwnerEvidence(t *testing.T) {
	row := bson.M{"_id": "a", "ownerUserId": "a", "relatedUserId": "b"}
	evidence := []bson.M{row, {"_id": "b", "ownerUserId": "b", "relatedUserId": "x"}, rateSingle("b", "a"), {"ownerUserId": "b", "relatedUserId": "a", "scoreGiven": 9, "updatedDate": "2025-02-01"}}
	if reciprocal(row, evidence) != 9 {
		t.Fatal(evidence)
	}
	in := affinityInputs{evidence: map[pairKey][]bson.M{{"a", "b"}: {row, {}, {"scoreGiven": 6}, {"scoreReceived": 8}, {"affinityScore": .2}}}}
	checkScore(t, in.ownerSignal(affinityConfig{}, row, "a", "b"), .4)
	in.calculate(bson.M{}, affinityConfig{})
}

func TestPairSnapshotBoundaries(t *testing.T) {
	key := pairKey{"a", "b"}
	if pairOf(bson.M{"campaignId": "c"}).left != "" || ratingPair(bson.M{"relatedUserId": "a"}).left != "" {
		t.Fatal("invalid pair")
	}
	if rating(bson.M{"scoreReceived": 5}) != 5 || rating(bson.M{"scoreGiven": 11}) != 0 {
		t.Fatal("incorrect rating bounds")
	}
	for _, invalid := range []float64{0, 11, 2.5} {
		detail := bson.M{"version": 1, "profileType": "dating-pair", "criteria": bson.M{"chemistry": invalid, "interests": 5, "values": 5, "compatibility": 5}}
		if validRatingSnapshot(detail, 5) {
			t.Fatal(detail)
		}
	}
	if validRatingSnapshot(nil, 0) || validRatingSnapshot(bson.M{"profileType": "dating"}, 0) || validRatingSnapshot(bson.M{"profileType": "dating", "version": 1}, 0) {
		t.Fatal("missing snapshot details")
	}
	for _, bridge := range []string{"", "a", "b", "third"} {
		a, b := ratePair("a", "b"), ratePair("a", "b")
		a["ownerUserId"], b["ownerUserId"] = "a", "b"
		for _, r := range []bson.M{a, b} {
			r["socialContext"] = "separated-friends"
			r["bridgeUserId"] = bridge
		}
		delete(a, "updatedDate")
		if bridge == "third" {
			a["createdDate"] = "earlier"
		}
		got := pairSummary(key, []bson.M{{"mode": "single"}, {}, {"ownerUserId": "ignored"}, a, b})
		if got["voteCount"] != 2 || (got["bridgeCount"] == 1) != (bridge == "third") {
			t.Fatal(got)
		}
	}
	writes := pairWrites(map[pairKey][]bson.M{key: {{"mode": "pair"}}, {"b", "c"}: {{"mode": "single"}}}, nil)
	if len(writes) != 1 {
		t.Fatal(writes)
	}
}

func TestRatingPersistence(t *testing.T) {
	ctx := t.Context()
	fail, none := testdb.Failure(), rateRows()
	if rows, err := rawRates(ctx, nil, nil, nil); err != nil || rows != nil {
		t.Fatal(rows, err)
	}
	for _, keys := range [][]string{nil, {"key"}} {
		db := testdb.Offline(t, none)
		if _, err := rawRates(ctx, db.DB, []string{"a"}, keys); err != nil {
			t.Fatal(err)
		}
		clauses, _ := db.Commands[0].Lookup("filter", "$or").Array().Values()
		if len(clauses) != 2+len(keys) {
			t.Fatal(clauses)
		}
	}
	if _, err := persistRatings(ctx, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	inputs := []bson.D{rateRows(bson.M{"userId": "a"}), rateRows(bson.M{"userId": "a", "entries": bson.A{}}), none, none}
	for i := 0; i <= len(inputs); i++ {
		db := testdb.Offline(t, append(slices.Clone(inputs[:i]), fail)...)
		if _, err := persistRatings(ctx, db.DB, []bson.M{rateSingle("a", "b")}, nil); err == nil || len(db.Commands) != i+1 {
			t.Fatal(i, err, len(db.Commands))
		}
	}
	pair, single, rev := ratePair("a", "b"), rateSingle("a", "b"), rateSingle("b", "a")
	pair["_id"], single["_id"], rev["_id"] = "pair", "single", "rev"
	evidence := []bson.M{pair, rev, rateSingle("x", "y")}
	db := ratingDB(t, inputs...)
	got, err := persistRatings(ctx, db.DB, []bson.M{pair, single, {"_id": "bad"}}, evidence)
	if err != nil || got["a"] == nil || single["mutuallyRated"] != true {
		t.Fatal(err, got, single)
	}
	writes, _ := db.Commands[4].Lookup("updates").Array().Values()
	if len(writes) != 4 || writes[3].Document().Lookup("q", "_id").StringValue() != "pair-average:a:b" {
		t.Fatal(writes)
	}
}
