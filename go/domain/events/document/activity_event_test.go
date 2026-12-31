package document

import (
	"go.mongodb.org/mongo-driver/v2/bson"
	"testing"
)

func TestTournamentStageSelection(t *testing.T) {
	if got := TournamentCurrentStage(bson.A{nil, bson.M{"optional": true, "tournamentLeaderboardType": "score"}}); got != nil {
		t.Fatal(got)
	}
	first := bson.M{"id": "one", "tournamentLeaderboardType": " FIFA ", "stageStatus": "f"}
	current := bson.M{"id": "two", "tournamentGroupCapacityMin": 1, "stageStatus": " sr "}
	next := bson.M{"id": "three", "tournamentGroupCapacityMax": 2}
	items := bson.A{bson.M{}, first, current, next}
	if got := TournamentCurrentStage(items); got["id"] != "two" || got["status"] != "SR" || got["stageNumber"] != 2 || got["totalStages"] != 3 {
		t.Fatal(got)
	}
	current["stageStatus"] = "F"
	if got := TournamentCurrentStage(items); got["status"] != "A" || got["id"] != "three" || !HasLeaderboard(bson.M{"tournamentLeaderboardType": "score"}) {
		t.Fatal(got)
	}
}
