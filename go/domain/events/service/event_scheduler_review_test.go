package service

import (
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestTournamentStageReviewEligibility(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	const past = "2020-01-01T10:00"
	const future = "2030-01-01T10:00:00Z"
	for _, tc := range []struct {
		name              string
		stage             bson.M
		canStart, closing bool
		want              string
	}{
		{"no tournament", nil, true, false, ""},
		{"closed", bson.M{"stageStatus": "F"}, true, true, ""},
		{"open end", bson.M{}, true, true, ""},
		{"still active", bson.M{"endAt": future}, true, true, ""},
		{"ended", bson.M{"endAt": past}, true, true, "SR"},
		{"previous stage", bson.M{}, false, false, ""},
		{"updated", bson.M{"stageStatusUpdatedAt": "now"}, true, false, ""},
		{"finalized", bson.M{"stageFinalizedAt": "now"}, true, false, ""},
		{"invalid", bson.M{"startAt": "invalid"}, true, false, ""},
		{"started", bson.M{"startAt": "2020-01-01T10:00:00"}, true, false, ""},
		{"pending", bson.M{"startAt": future}, true, false, "RS"},
	} {
		if tc.stage != nil {
			tc.stage["tournamentLeaderboardType"] = "Score"
		}
		if reviewStage(tc.stage, tc.canStart, tc.closing, now, "stamp") != (tc.want != "") || tc.want != "" && (tc.stage["stageStatus"] != tc.want || tc.stage["stageStatusUpdatedAt"] != "stamp") {
			t.Fatal(tc.name, tc.stage)
		}
	}
}
func TestReviewTournamentStages(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	none, fail, ok := eventRows(), testdb.Failure(), testdb.Written(1)
	stage := bson.M{"id": "s", "tournamentLeaderboardType": "Fifa", "endAt": "2025-01-01T12:00:00Z"}
	row := bson.M{"sourceId": "e", "status": "A", "subEvents": bson.A{stage}}
	ended := eventRows(row)
	future := eventRows(bson.M{"sourceId": "e", "status": "A", "subEvents": bson.A{bson.M{"id": "s", "tournamentLeaderboardType": "Score", "startAt": "2027-01-01T12:00:00Z"}}})
	generated := eventRows(bson.M{"sourceId": "e", "status": "A", "startAtIso": "2025-01-01T10:00", "subEventDefinitions": bson.A{bson.M{"id": "s", "durationMinutes": 20, "tournamentLeaderboardType": "Score"}}})
	runtime := eventRows(bson.M{"ownerId": "e", "subEventId": "s", "stageStatus": "A", "stageResultRevision": 1})
	for _, tc := range []struct {
		name  string
		steps []bson.D
		count int
	}{
		{"lookup", []bson.D{fail}, -1}, {"malformed", []bson.D{eventRows(bson.M{"sourceId": "e", "status": "A", "subEventDefinitions": bson.A{"bad"}})}, -1},
		{"skip", []bson.D{eventRows(bson.M{}, bson.M{"status": "D", "sourceId": "d"}), none}, 0},
		{"start", []bson.D{future, ok, none}, 1}, {"start failure", []bson.D{future, fail}, -1},
		{"runtimes", []bson.D{ended, fail}, -1}, {"conflict", []bson.D{ended, none, testdb.Written(0)}, -1},
		{"runtime failure", []bson.D{ended, runtime, fail}, -1}, {"close", []bson.D{ended, none, ok}, 1},
		{"generated", []bson.D{generated, runtime, ok}, 1},
		{"duplicate", []bson.D{eventRows(row, row), runtime, ok, ok, ok}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			n, err := ReviewTournamentStages(t.Context(), db.DB, nil, now)
			if (err != nil) != (tc.count < 0) || err == nil && n != tc.count || len(db.Commands) != len(tc.steps) {
				t.Fatal(n, err, db.Commands)
			}
			if tc.name == "duplicate" && db.Commands[2].Lookup("updates", "0", "u", "$set", "stageStatus").StringValue() != "SR" {
				t.Fatal(db.Commands)
			}
		})
	}
}
