package service

import (
	"context"
	"slices"
	"testing"

	groups "github.com/fssrepository/myscoutee-backend/go/domain/groups/api"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	notify "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/api"
	"go.mongodb.org/mongo-driver/v2/bson"
)

type communityOutbox struct {
	notify.NotificationDelivery
	keys    []string
	intents []notify.NotificationIntent
	err     error
}

func (box *communityOutbox) EnqueueOnce(_ context.Context, key string, in notify.NotificationIntent) (*notify.Receipt, error) {
	box.keys = append(box.keys, key)
	box.intents = append(box.intents, in)
	return &notify.Receipt{ID: "receipt"}, box.err
}
func communityGroup() bson.D { return communityRows(bson.M{"_id": "g", "name": "Group"}) }
func communityMembers() bson.D {
	return communityRows(bson.M{"userId": "owner", "role": "Admin"}, bson.M{"userId": "member", "role": "Member"})
}

func TestSaveNewCase(t *testing.T) {
	for _, tc := range []struct {
		name, actor string
		want        int
	}{
		{"invalid", "owner", 400}, {"no group", "owner", 400}, {"group error", "owner", 503}, {"base", "owner", 404}, {"outside", "other", 404},
		{"member all", "member", 403}, {"member invites", "member", 403}, {"member private", "member", 200}, {"unknown user", "owner", 400}, {"all", "owner", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := SaveCaseRequest{CommunityID: "g", Title: " Issue ", Description: new("details"), CaseType: "fault", AudienceAll: true}
			steps := []bson.D{communityGroup(), communityMembers()}
			switch tc.name {
			case "invalid":
				q.Title = ""
			case "no group":
				q.CommunityID = ""
			case "group error":
				steps[0] = testdb.Failure()
			case "base":
				q.CommunityID = groups.BaseIDs[1]
			case "member invites":
				q.AudienceAll = false
				q.AudienceAccountIDs = []string{"owner"}
			case "member private":
				q.AudienceAll = false
				q.AudienceAccountIDs = []string{"member"}
			case "unknown user":
				q.AudienceAll = false
				q.AudienceAccountIDs = []string{"other"}
			}
			got, status := SaveCase(t.Context(), communityDB(t, steps...).DB, tc.actor, q)
			if status != tc.want {
				t.Fatal(status, got)
			}
			if status == 200 && (got.Action != "created" || got.Conversation.Title != "Issue" || got.Conversation.States[tc.actor] != "accepted" || len(got.Conversation.Participants) != 2) {
				t.Fatal(got)
			}
		})
	}
}

func TestSaveCurrentCase(t *testing.T) {
	for _, tc := range []struct {
		name string
		want int
	}{{"missing", 404}, {"nonowner", 403}, {"trash", 403}, {"version", 409}, {"scheduled", 200}, {"edit", 200}, {"legacy", 200}, {"wrong type", 409}} {
		t.Run(tc.name, func(t *testing.T) {
			q := SaveCaseRequest{ID: new("case"), Title: "Issue", Description: new("note"), CaseType: "maintenance", Version: new(int64(1)), AudienceAll: true}
			row := communityCase()
			row["communityId"] = "g"
			row["participantAccountIds"] = bson.A{"owner", "member", "removed", "declined", "invited"}
			row["memberStates"] = bson.M{"removed": "removed", "declined": "declined", "invited": "invited"}
			actor := "owner"
			switch tc.name {
			case "nonowner":
				actor = "member"
			case "trash":
				row["status"] = "trash"
			case "version":
				q.Version = nil
			case "scheduled":
				delete(row, "communityId")
				row["scheduledTaskId"] = "task"
			case "legacy":
				row["version"] = int32(1)
			case "wrong type":
				row["version"] = "1"
			}
			steps := []bson.D{communityRows(row)}
			if tc.name == "missing" {
				steps[0] = communityRows()
			}
			if tc.name != "scheduled" {
				steps = append(steps, communityGroup(), communityMembers())
			}
			got, status := SaveCase(t.Context(), communityDB(t, steps...).DB, actor, q)
			if status != tc.want {
				t.Fatal(status, got)
			}
			if status == 200 && (got.Action != "updated" || got.Record["version"] != int64(2) || slices.Contains(got.Conversation.Participants, "removed") || len(got.Record["attentionAccountIds"].(bson.A)) != 2) {
				t.Fatal(got)
			}
		})
	}
	if _, status := persistCase(t.Context(), communityDB(t, testdb.Failure()).DB, communityCase(), nil, audience{}, "create"); status != 503 {
		t.Fatal(status)
	}
	if _, status := persistCase(t.Context(), communityDB(t).DB, bson.M{"_id": "case", "offers": 1}, nil, audience{}, "create"); status != 503 {
		t.Fatal(status)
	}
}

func TestCaseNotifications(t *testing.T) {
	ctx := t.Context()
	change := &CaseChange{Record: communityCase(), Conversation: caseConversation(communityCase()), Action: "updated"}
	box := &communityOutbox{}
	if err := change.Notify(ctx, testdb.Offline(t, testdb.Failure()).DB, "owner", box); err == nil {
		t.Fatal("missing error")
	}
	if err := change.Notify(ctx, testdb.Offline(t, communityRows()).DB, "owner", box); err != nil {
		t.Fatal(err)
	}
	change.Conversation.Participants = []string{"owner", "invited", "removed", "member"}
	change.Conversation.States = map[string]string{"invited": "invited", "removed": "removed"}
	for _, tc := range []struct{ action, occurrence, key string }{{"updated", "", "case-updated:case:1"}, {"reminder", "", "case-reminder:case"}, {"reminder", "occ", "case-reminder:occ"}} {
		change.Action, change.OccurrenceKey = tc.action, tc.occurrence
		db := testdb.Offline(t, communityRows(bson.M{"userId": "profile"}))
		if err := change.Notify(ctx, db.DB, "owner", box); err != nil {
			t.Fatal(err)
		}
		ids := db.Commands[0].Lookup("filter", "accountUserId", "$in").Array()
		if ids.Index(0).StringValue() != "invited" || ids.Index(1).StringValue() != "member" || box.keys[len(box.keys)-1] != tc.key || !slices.Equal(box.intents[len(box.intents)-1].RecipientUserIDs, []string{"profile"}) {
			t.Fatal(ids, box.keys)
		}
	}
	change.Conversation.Participants = nil
	if err := change.Notify(ctx, nil, "owner", box); err != nil || len(box.keys) != 3 {
		t.Fatal(err, box.keys)
	}
}
