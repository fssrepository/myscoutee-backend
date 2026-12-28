package service

import (
	"testing"

	groups "github.com/fssrepository/myscoutee-backend/go/domain/groups/api"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestFeedbackBlocksBeforeCardLimit(t *testing.T) {
	user := bson.M{"userId": "me", "blockedUserIds": bson.A{"first"}}
	event := bson.M{"sourceId": "e", "creatorUserId": "host", "acceptedMemberUserIds": bson.A{"me", "first", "second", "a", "b", "c", "d", "e"}}
	profiles := []bson.M{{"userId": "host", "blockedUserIds": bson.A{"me"}}, {"userId": "first"}, {"userId": "second", "blockedUserIds": bson.A{"me"}}}
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		profiles = append(profiles, bson.M{"userId": id})
	}
	db := testdb.Offline(t, testdb.Rows("users", profiles...))
	result, err := cardsByEvent(t.Context(), db.DB, user, []bson.M{event})
	if err != nil || len(result["e"]) != 5 {
		t.Fatal(err, result)
	}
	for i, card := range result["e"] {
		if card["targetUserId"] != profiles[i+3]["userId"] || card["blockedUserIds"] != nil {
			t.Fatal(card)
		}
	}
	if len(db.Commands) != 1 || db.Commands[0].Lookup("projection", "blockedUserIds").AsInt64() != 1 {
		t.Fatal(db.Commands)
	}
}

func TestFeedbackBlocksOnStoredResponses(t *testing.T) {
	hidden := []string{"blocked"}
	db := testdb.Offline(t, testdb.Rows(states), testdb.Rows("feedbackAnswers"), testdb.Rows("feedbackAnswers"), testdb.Rows(states))
	if _, err := receivedEntries(t.Context(), db.DB, "me", []string{"e"}, hidden); err != nil {
		t.Fatal(err)
	}
	if _, err := QueryStates(t.Context(), db.DB, "me", hidden); err != nil {
		t.Fatal(err)
	}
	for _, command := range db.Commands[:2] {
		if command.Lookup("filter", "viewerUserId", "$nin", "1").StringValue() != "blocked" {
			t.Fatal(command)
		}
	}
	for _, command := range db.Commands[1:3] {
		if command.Lookup("filter", "targetUserId", "$nin", "0").StringValue() != "blocked" {
			t.Fatal(command)
		}
	}
}

func TestFeedbackBlocksAcrossCommunityProfiles(t *testing.T) {
	profile := bson.M{"userId": "viewer-profile", "accountUserId": "viewer", "workspaceGroupId": groups.BaseIDs[1]}
	db := testdb.Offline(t, testdb.Rows("communityGroups", bson.M{"policy": bson.M{"workspace": true}}), testdb.Rows("activityMembers", bson.M{"status": "accepted"}),
		testdb.Rows("users", profile), bson.D{{Key: "ok", Value: 1}, {Key: "values", Value: bson.A{"peer"}}},
		testdb.Rows(evaluations),
		testdb.Rows("users", bson.M{"userId": "viewer", "menuCounters": bson.M{"feedbackEvaluation_pending": 2, "feedbackEvaluation_received": 1}}),
		testdb.Rows(evaluations, bson.M{"viewerAccountId": "viewer", "status": "pending"}, bson.M{"viewerAccountId": "peer", "status": "feedbacked"}),
		testdb.Rows(evaluations))
	_, counts, total, status := evaluationWindow(t.Context(), db.DB, profile, []string{"opaque-profile-id"}, "", "pending", 0, 10)
	if status != 0 || total != 1 || counts["received"] != 0 {
		t.Fatal(counts, total, status, db.Commands)
	}
	if status := EvaluationAction(t.Context(), db.DB, "viewer", "id", []string{"peer"}, EvaluationCommand{Action: "submit"}, nil); status != 404 {
		t.Fatal(status)
	}
	if len(db.Commands) != 8 || db.Commands[3].Lookup("query", "userId", "$in", "0").StringValue() != "opaque-profile-id" {
		t.Fatal(db.Commands)
	}
	for _, i := range []int{4, 7} {
		if db.Commands[i].Lookup("filter", "providerAccountId", "$nin", "0").StringValue() != "peer" {
			t.Fatal(db.Commands[i])
		}
	}
}

func TestFeedbackEvaluationBoundary(t *testing.T) {
	events := make([]pageItem, 5)
	for i, tc := range []struct{ events, skip, remaining int }{{3, 0, 0}, {2, 0, 1}, {0, 1, 3}, {0, 4, 3}} {
		page, skip, remaining := (PageQuery{Page: int32(i), PageSize: 3}).window(events)
		if len(page) != tc.events || skip != int64(tc.skip) || remaining != tc.remaining {
			t.Fatal(i, len(page), skip, remaining)
		}
	}
}
