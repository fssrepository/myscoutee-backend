package service

import (
	"github.com/fssrepository/myscoutee-backend/go/domain/community/dto"
	groups "github.com/fssrepository/myscoutee-backend/go/domain/groups/api"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"slices"
	"testing"
)

func communityCase() bson.M {
	return bson.M{"_id": "case", "version": int64(1), "baseGroupId": groups.BaseIDs[1], "ownerAccountId": "owner", "participantAccountIds": bson.A{"owner", "member"}, "caseType": "fault", "status": "open", "counterState": bson.M{}}
}
func workspaceSteps(id string) []bson.D {
	return []bson.D{communityRows(bson.M{"groupType": "community", "policy": bson.M{"workspace": true}}), communityRows(bson.M{"role": "Member"}), communityRows(bson.M{"userId": id + "-profile", "accountUserId": id})}
}

func TestCaseTransitions(t *testing.T) {
	for _, tc := range []struct{ from, action, to string }{
		{"open", "start", "in-progress"}, {"in-progress", "start", ""}, {"open", "complete", "completed"}, {"in-progress", "cancel", "cancelled"}, {"closed", "complete", ""},
		{"open", "trash", "trash"}, {"trash", "trash", ""}, {"completed", "reopen", "open"}, {"cancelled", "reopen", "open"}, {"trash", "reopen", "open"}, {"open", "reopen", ""},
	} {
		if got := transition(tc.from, tc.action); got != tc.to {
			t.Error(tc, got)
		}
	}
}

func TestCaseMembershipActions(t *testing.T) {
	for _, tc := range []struct {
		name, action, actor, current string
		want                         int
		result                       string
	}{
		{"unknown", "other", "owner", "", 400, ""}, {"start", "start", "owner", "", 200, "in-progress"}, {"denied", "start", "member", "", 403, ""}, {"not closed", "reopen", "owner", "", 409, ""},
		{"existing owner", "take-over", "member", "", 403, ""}, {"trash", "take-over", "member", "", 403, ""}, {"left", "take-over", "member", "left", 403, ""},
		{"invited", "take-over", "member", "invited", 200, "open"}, {"accepted", "take-over", "member", "accepted", 200, "open"},
		{"join trash", "join", "member", "", 403, ""}, {"outsider", "join", "x", "", 403, ""}, {"removed", "join", "member", "removed", 403, ""},
		{"already joined", "join", "member", "accepted", 200, "open"}, {"accept", "join", "member", "invited", 200, "open"},
		{"wrong decline", "decline", "member", "accepted", 409, ""}, {"wrong leave", "leave", "member", "invited", 409, ""},
		{"decline", "decline", "member", "invited", 200, "open"}, {"owner leaves", "leave", "owner", "accepted", 200, "trash"}, {"regular leaves", "leave", "member", "accepted", 200, "open"},
		{"last invite", "leave", "owner", "accepted", 200, "open"}, {"support accept", "accept-invite", "member", "invited", 200, "open"}, {"support decline", "decline-invite", "member", "invited", 200, "open"},
		{"no invite", "accept-invite", "member", "accepted", 403, ""}, {"stale", "edit-offer", "owner", "", 409, ""}, {"stale board", "save-board-task", "owner", "", 409, ""},
		{"missing offer", "edit-offer", "owner", "", 409, ""}, {"offer", "accept-offer", "owner", "", 200, "open"},
		{"missing task", "delete-board-task", "owner", "", 404, ""}, {"task", "delete-board-task", "owner", "", 200, "open"},
		{"roster", "start", "owner", "", 503, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := communityCase()
			cmd := dto.CaseCommand{Action: tc.action, OfferID: "o", TaskID: "t"}
			if tc.current != "" {
				row["memberStates"] = bson.M{tc.actor: tc.current}
			}
			if tc.action == "take-over" && tc.name != "existing owner" {
				delete(row, "ownerAccountId")
			}
			if tc.name == "trash" || tc.name == "join trash" {
				row["status"] = "trash"
			}
			var steps []bson.D
			switch tc.name {
			case "outsider", "removed":
				row["communityId"] = "g"
				steps = []bson.D{communityRows(bson.M{})}
			case "accept", "decline", "support accept", "support decline", "no invite":
				row["support"] = bson.A{bson.M{"accountId": "other"}, bson.M{"accountId": "member", "status": tc.current}, bson.M{"accountId": "other2"}}
			case "owner leaves":
				row["participantAccountIds"] = bson.A{"owner"}
			case "last invite":
				row["memberStates"] = bson.M{"member": "invited"}
			case "missing offer":
				cmd.Version = new(int64(1))
			case "offer":
				row["offers"] = bson.A{bson.M{"id": "o"}}
			case "task":
				row["boardTasks"] = bson.A{bson.M{"id": "t"}}
			case "roster":
				delete(row, "counterState")
				row["communityId"] = "g"
				steps = []bson.D{testdb.Failure()}
			}
			db := communityDB(t, append([]bson.D{communityRows(row)}, steps...)...)
			got, code := CaseAction(t.Context(), db.DB, tc.actor, "case", cmd)
			if code != tc.want || tc.want == 200 && (got == nil || got.Record["status"] != tc.result) {
				t.Fatal(code, got, len(db.Commands))
			}
			if tc.name == "owner leaves" && (got.Record["ownerAccountId"] != nil || got.Action != "owner-left") {
				t.Fatal(got)
			}
			if tc.name == "already joined" && len(db.Commands) != 1 {
				t.Fatal("rewrote unchanged case")
			}
			if tc.action == "take-over" && code == 200 && got.Conversation.Owner != tc.actor {
				t.Fatal(got)
			}
		})
	}
	if _, code := CaseAction(t.Context(), testdb.Offline(t, communityRows()).DB, "u", "missing", dto.CaseCommand{}); code != 404 {
		t.Fatal(code)
	}
}

func TestManageCaseParticipants(t *testing.T) {
	for _, tc := range []struct {
		name, action string
		ids          []string
		want         int
	}{
		{"member", "invite-members", []string{"other"}, 403}, {"trash", "invite-chat", []string{"member"}, 403},
		{"empty", "remove-member", nil, 403}, {"large", "invite-members", make([]string, 101), 403},
		{"missing workspace", "invite-members", []string{"x"}, 404}, {"invite", "invite-members", []string{"member", "x", "x"}, 200},
		{"self", "remove-member", []string{"owner"}, 400}, {"unknown", "remove-member", []string{"x"}, 400}, {"remove", "remove-member", []string{"member"}, 200},
		{"chat denied", "invite-chat", []string{"x"}, 403}, {"chat", "invite-chat", []string{"member"}, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := communityCase()
			actor := "owner"
			if tc.name == "member" {
				actor = "member"
			}
			if tc.name == "trash" {
				row["status"] = "trash"
			}
			row["memberStates"] = bson.M{"removed": "removed", "declined": "declined", "left": "left"}
			row["participantAccountIds"] = bson.A{"owner", "member", "removed", "declined", "left"}
			steps := []bson.D{communityRows(row)}
			if tc.name == "invite" {
				steps = append(steps, workspaceSteps("member")...)
				steps = append(steps, workspaceSteps("x")...)
			}
			got, code := CaseAction(t.Context(), communityDB(t, steps...).DB, actor, "case", dto.CaseCommand{Action: tc.action, MemberAccountIDs: tc.ids})
			if code != tc.want {
				t.Fatal(code, got)
			}
			if tc.name == "invite" && (got.Conversation.States["x"] != "invited" || len(got.Conversation.Participants) != 6 || len(got.Record["attentionAccountIds"].(bson.A)) != 2) {
				t.Fatal(got)
			}
			if tc.name == "remove" && slices.Contains(got.Conversation.Participants, "member") {
				t.Fatal(got)
			}
			if tc.name == "chat" && !slices.Equal(got.Conversation.Chat, []string{"member"}) {
				t.Fatal(got)
			}
		})
	}
}

func TestProviderInvitationEligibility(t *testing.T) {
	base := groups.BaseIDs[1]
	profile := bson.M{"accountUserId": "actor", "userId": "a"}
	owner := communityRows(bson.M{"baseGroupId": base, "ownerAccountId": "p", "status": "published"})
	staff := communityRows(bson.M{"baseGroupId": base, "ownerAccountId": "business", "staffAccountIds": bson.A{"p"}, "status": "published"})
	for _, tc := range []struct {
		name              string
		service, profiles bson.D
		want              int
	}{
		{"read failure", testdb.Failure(), nil, 503}, {"absent", communityRows(), nil, 404}, {"other workspace", communityRows(bson.M{}), nil, 400},
		{"draft", communityRows(bson.M{"baseGroupId": base}), nil, 400}, {"not staff", communityRows(bson.M{"baseGroupId": base, "status": "published"}), nil, 400},
		{"profiles", owner, testdb.Failure(), 503}, {"unknown", owner, communityRows(), 403},
		{"blocked owner", staff, communityRows(profile, bson.M{"accountUserId": "business", "blockedUserIds": bson.A{"a"}}), 403},
		{"staff", staff, communityRows(profile), 200}, {"owner", owner, communityRows(profile), 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			steps := append(workspaceSteps("p"), tc.service, tc.profiles)
			if code := checkProvider(t.Context(), communityDB(t, steps...).DB, "actor", "p", new("svc")); code != tc.want {
				t.Fatal(code)
			}
		})
	}
}

func TestCaseRecommendsAndInvitesProviders(t *testing.T) {
	for _, tc := range []struct {
		name, action string
		want         int
	}{
		{"no provider", "recommend", 400}, {"trash", "recommend", 400}, {"no workspace", "invite-provider", 404},
		{"forbidden", "recommend", 403}, {"member", "recommend", 200}, {"owner", "recommend", 200},
		{"not manager", "invite-provider", 403}, {"invite", "invite-provider", 200}, {"retry", "invite-provider", 200},
		{"accepted", "invite-provider", 200}, {"new service", "invite-provider", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := communityCase()
			delete(row, "counterState")
			actor := "owner"
			cmd := dto.CaseCommand{Action: tc.action, ProviderAccountID: new("p")}
			switch tc.name {
			case "no provider":
				cmd.ProviderAccountID = nil
			case "trash":
				row["status"] = "trash"
			case "member", "not manager":
				actor = "member"
			case "forbidden":
				actor = "member"
				row["memberStates"] = bson.M{"member": "invited"}
			case "owner":
				row["memberStates"] = bson.M{"owner": "left"}
			case "accepted":
				row["participantAccountIds"] = bson.A{"owner", "p"}
			case "new service":
				cmd.ServiceID = new("svc")
			}
			row["recommendations"] = bson.A{bson.M{"accountId": "other"}, bson.M{"accountId": actor, "providerAccountId": "different"}, bson.M{"accountId": actor, "providerAccountId": "p"}}
			prior := bson.M{"accountId": "p", "status": "declined"}
			if tc.name == "retry" {
				prior["status"] = "invited"
			}
			row["support"] = bson.A{bson.M{"accountId": "other"}, prior}
			if tc.name == "accepted" {
				delete(row, "support")
			}
			steps := []bson.D{communityRows(row)}
			if tc.name != "no workspace" {
				steps = append(steps, workspaceSteps("p")...)
				if cmd.ServiceID != nil {
					steps = append(steps, communityRows(bson.M{"baseGroupId": groups.BaseIDs[1], "ownerAccountId": "p", "status": "published"}))
				}
				steps = append(steps, communityRows(bson.M{"userId": "profile", "accountUserId": actor}))
			}
			db := communityDB(t, steps...)
			result, status := CaseAction(t.Context(), db.DB, actor, "case", cmd)
			if status != tc.want {
				t.Fatal(status, result)
			}
			if status != 200 {
				return
			}
			if tc.action == "recommend" && len(result.Record["recommendations"].(bson.A)) != 3 {
				t.Fatal(result)
			}
			if tc.name == "retry" && len(db.Commands) != len(steps) {
				t.Fatal("duplicate invitation")
			}
			if tc.name == "invite" && result.Conversation.States["p"] != "invited" || tc.name == "accepted" && result.Conversation.States["p"] != "accepted" {
				t.Fatal(result)
			}
		})
	}
}
