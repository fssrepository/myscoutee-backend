package service

import (
	"math"
	"slices"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func checkScore(t *testing.T, got, want float64) {
	t.Helper()
	if math.IsNaN(got) || math.Abs(got-want) > 1e-8 {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// Matches the reciprocal rating cases in AffinityCalculationServiceTest.
// A different campaign or a repeat of the same record cannot supply the reverse vote.
func TestReciprocalRating(t *testing.T) {
	for _, tc := range []struct {
		name            string
		given, received int
		want            float64
	}{
		{"balanced", 5, 5, .5},
		{"imbalanced", 9, 1, .18},
		{"one-sided", 8, 0, .8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := bson.M{"ownerUserId": "a", "relatedUserId": "b", "mode": "single", "syncKey": "this", "scoreGiven": tc.given, "campaignId": "spring"}
			reverse := func(key, campaign, when string, n int) bson.M {
				return bson.M{"ownerUserId": "b", "relatedUserId": "a", "syncKey": key, "campaignId": campaign, "scoreGiven": n, "updatedDate": when}
			}
			evidence := []bson.M{
				reverse("same", "spring", "2026-03-02", tc.received),
				reverse("other", "autumn", "2026-11-02", 10),
				reverse("THIS", "spring", "2026-03-03", 10),
				{"ownerUserId": "a", "relatedUserId": "b", "campaignId": "spring", "scoreGiven": 10, "updatedDate": "2026-03-06"},
			}
			if tc.received > 0 {
				evidence = append(evidence, reverse("older", "spring", "2026-03-01", 10))
			}
			in := affinityInputs{evidence: map[pairKey][]bson.M{ratingPair(row): evidence}}
			in.calculate(row, newAffinityConfig(nil))
			if row["mutuallyRated"] != (tc.received > 0) || number(row["scoreReceived"], 0) != float64(tc.received) || row["evidenceConfidence"] != 1.0 {
				t.Fatalf("wrong reverse vote or confidence: %v", row)
			}
			checkScore(t, row["affinityScore"].(float64), tc.want)
		})
	}
}

func TestProfileSignalsSkipMissingFieldsAndRespectWeights(t *testing.T) {
	details := func(label, value string) bson.M {
		return bson.M{"profileDetails": bson.A{bson.M{"rows": bson.A{bson.M{"label": label, "labelKey": "profile.details.interest", "options": bson.A{value}}}}}}
	}
	traits := func(id string, percent int) bson.M {
		return bson.M{"impressions": bson.M{"member": bson.M{"personalityTraits": bson.A{bson.M{"id": id, "percent": percent, "label": "Friendly"}}}}}
	}
	for _, tc := range []struct {
		name         string
		left, right  bson.M
		weight, want float64
	}{
		{"missing physique", bson.M{"languages": bson.A{"hu", "en", "HU"}}, bson.M{"languages": bson.A{"en"}, "physique": "athletic"}, 2, .5},
		{"observed disagreement", bson.M{"languages": bson.A{"hu", "en"}, "physique": "slim"}, bson.M{"languages": bson.A{"en"}, "physique": "athletic"}, 5, .2},
		{"translated details", details("Érdeklődés", " Music "), details("Interest", "music"), 2, 1},
		{"matching trait", traits("kind", 85), traits("Kind", 40), 4, 1},
		{"different trait IDs", traits("kind", 85), traits("funny", 85), 4, 0},
		{"no trait evidence", traits("kind", 0), traits("kind", 40), 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var s signals
			newAffinityConfig(nil).compatibility(&s, tc.left, tc.right, nil, nil)
			checkScore(t, s.weight, tc.weight)
			if tc.weight > 0 {
				checkScore(t, s.mean(), tc.want)
			} else if !math.IsNaN(s.mean()) {
				t.Fatal("missing signal counted as disagreement")
			}
		})
	}
	in := affinityInputs{users: map[string]bson.M{"a": {"languages": bson.A{"music"}}, "b": {"languages": bson.A{"chess"}}}}
	cfg := newAffinityConfig(bson.M{"rating": bson.M{"singleOneSided": bson.M{"multiplier": 0}},
		"profileRules": bson.A{bson.M{"field": "languages", "multiplier": 1, "strategy": "intersection"}}})
	row := bson.M{"ownerUserId": "a", "relatedUserId": "b", "scoreGiven": 10}
	in.calculate(row, cfg)
	checkScore(t, row["affinityScore"].(float64), 0)
}

func TestAffinityUsesStableExperienceKeysAndConfiguredDistances(t *testing.T) {
	var s signals
	newAffinityConfig(nil).compatibility(&s, bson.M{}, bson.M{},
		bson.A{bson.M{"type": "Workspace", "org": "Acme", "title": "Designer"}},
		bson.A{bson.M{"type": "workspace", "org": "ACME", "title": "Developer"}})
	checkScore(t, s.weight, 7)
	checkScore(t, s.mean(), 4./7)
	point := func(lat float64) bson.M {
		return bson.M{"locationCoordinates": bson.M{"latitude": lat, "longitude": 18.0}}
	}
	for _, tc := range []struct {
		kind string
		want float64
	}{
		{"linear", .51}, {"bucketed", .5}, {"exponential", (math.Exp(-1.47) - math.Exp(-3)) / (1 - math.Exp(-3))},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			c := newAffinityConfig(bson.M{"distance": bson.M{"strategy": tc.kind, "maxMeters": math.Pi * 6371000 / 180, "multiplier": 3}})
			var near, far signals
			c.compatibility(&near, point(47), point(47.49), nil, nil)
			c.compatibility(&far, point(47), point(49), nil, nil)
			checkScore(t, near.mean(), tc.want)
			checkScore(t, far.mean(), 0)
		})
	}
}

func TestPairSuggestionUsesOwnerEvidenceOnlyInsideNetwork(t *testing.T) {
	user := func(lang string) bson.M { return bson.M{"languages": bson.A{lang}} }
	in := affinityInputs{users: map[string]bson.M{"a": user("music"), "b": user("music"), "voter": user("chess")}}
	cfg := newAffinityConfig(bson.M{"profileRules": bson.A{bson.M{"field": "languages", "multiplier": 8}}})
	row := bson.M{"mode": "pair", "ownerUserId": "voter", "relatedUserId": "a", "secondaryRelatedUserId": "b", "scoreGiven": 8, "socialContext": "separated-friends"}
	in.calculate(row, cfg)
	checkScore(t, row["affinityScore"].(float64), 12./16)
	in.evidence = map[pairKey][]bson.M{
		{"a", "voter"}: {{"affinityScore": .9}},
		{"b", "voter"}: {{"scoreGiven": 9, "scoreReceived": 9}},
	}
	in.calculate(row, cfg)
	checkScore(t, row["affinityScore"].(float64), (12+3*.45)/16)
	delete(row, "socialContext")
	in.calculate(row, cfg)
	checkScore(t, row["affinityScore"].(float64), .96)
	if row["mutuallyRated"] != false {
		t.Fatal("suggestion marked as a mutual rating")
	}
}

func TestConfidenceChangesEvidenceWeightWithoutChangingAffinity(t *testing.T) {
	for _, tc := range []struct {
		name   string
		member bson.M
		want   float64
	}{
		{"legacy", nil, 1},
		{"no shows", bson.M{"averageRating": 5, "peopleMet": 20, "noShowCount": 2}, .6},
		{"penalty cap", bson.M{"averageRating": 10, "noShowCount": 12}, .2},
		{"limited evidence", bson.M{"repeatCount": 5, "personalityTraits": bson.A{bson.M{"evidenceCount": 10}}}, .5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := affinityInputs{users: map[string]bson.M{"a": {"impressions": bson.M{"member": tc.member}}}}
			row := bson.M{"mode": "single", "ownerUserId": "a", "relatedUserId": "b", "scoreGiven": 8, "scoreReceived": 8}
			in.calculate(row, newAffinityConfig(nil))
			checkScore(t, row["affinityScore"].(float64), .8)
			checkScore(t, row["evidenceConfidence"].(float64), tc.want)
			ev := affinityEvidence{counts: map[string]int32{}}
			ev.add(row)
			checkScore(t, ev.strongest, .8*tc.want)
			checkScore(t, ev.total/ev.weight, .8)
			if ev.counts["mutualSingleCount"] != 1 {
				t.Fatalf("evidence: %v", ev)
			}
		})
	}
}

func TestPairSummaryCountsLatestVotePerPersonOutsideCampaigns(t *testing.T) {
	pair := pairKey{"a", "b"}
	snapshot := bson.M{"profileType": "dating-pair", "criteria": bson.M{"chemistry": 9, "compatibility": 7, "values": 8, "interests": 8}, "version": 1, "average": 8}
	rows := []bson.M{
		{"mode": "pair", "campaignId": "other", "ownerUserId": "c", "scoreGiven": 10},
		{"mode": "pair", "aggregated": true, "ownerUserId": "d", "scoreGiven": 9},
		{"mode": "pair", "ownerUserId": "bridge", "socialContext": "separated-friends", "scoreGiven": 8, "updatedDate": "2026-11-02", "ratingSnapshots": bson.M{"bridge": snapshot}},
		{"mode": "pair", "ownerUserId": "bridge", "scoreGiven": 2},
		{"mode": "pair", "ownerUserId": "voter", "scoreGiven": 4, "ratingSnapshots": bson.M{"voter": snapshot}},
		{"mode": "single", "ownerUserId": "b", "relatedUserId": "a", "scoreGiven": 5, "scoreReceived": 6},
	}
	if pairSummary(pair, rows[:2]) != nil {
		t.Fatal("campaign or prior aggregate entered pair summary")
	}
	got := pairSummary(pair, rows)
	if got["voteCount"] != 2 || got["scoreReceived"] != 6.0 || got["bridgeUserId"] != "bridge" || got["bridgeCount"] != 1 ||
		got["detailedVoteCount"] != 1 || !slices.Equal(got["ratedUserIds"].([]string), []string{"a", "b"}) || got["createdDate"] != "2026-11-02" {
		t.Fatalf("wrong summary %v", got)
	}
	aggregate := object(object(got["ratingSnapshots"])["aggregate"])
	if aggregate["average"] != 8.0 || aggregate["profileType"] != "dating-pair" {
		t.Fatalf("invalid aggregate: %v", aggregate)
	}
}
