package service

import (
	"slices"
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestIntegrationOperations(t *testing.T) {
	for _, tc := range []struct {
		kind            string
		personal, read  bool
		allowed, denied string
	}{
		{"", true, true, "listAssets", "saveCase"},
		{"work", false, true, "listCampaigns", "createAssets"},
		{"community", false, true, "listServices", "createAssets"},
		{"", true, false, "createAssets", "listAssets"},
	} {
		got := operations(tc.kind, tc.personal, true, true, true, tc.read)
		if !slices.Contains(got, tc.allowed) || slices.Contains(got, tc.denied) || !slices.Contains(got, "inviteGroupParticipants") || !slices.Contains(got, "createEvents") {
			t.Fatal(tc, got)
		}
	}
}

func values(ids ...string) bson.D {
	return bson.D{{Key: "ok", Value: 1}, {Key: "values", Value: append([]string{}, ids...)}}
}

func TestGroupCapabilities(t *testing.T) {
	user := bson.M{"userId": "me"}
	work := bson.M{"userId": "profile", "accountUserId": "me", "workspaceGroupId": "g"}
	groups := testdb.Rows("communityGroups", bson.M{"_id": "b", "name": "Beta"}, bson.M{"_id": "a", "name": "Alpha"})
	noPolicy, fail := testdb.Rows("accessPolicyDefinitions"), testdb.Failure()
	for _, tc := range []struct {
		actor bson.M
		steps []bson.D
		want  int
	}{
		{work, []bson.D{testdb.Rows("communityGroups")}, 403},
		{work, []bson.D{fail}, 503},
		{user, []bson.D{fail}, 503},
		{user, []bson.D{values("g"), fail}, 503},
		{user, []bson.D{values(), fail}, 503},
		{user, []bson.D{values(), noPolicy, fail}, 503},
		{work, []bson.D{testdb.Rows("communityGroups", bson.M{"groupType": "work"}), values(), noPolicy}, 200},
		{user, []bson.D{values("a", "b"), groups, noPolicy, noPolicy}, 200},
	} {
		db := testdb.Offline(t, tc.steps...)
		ops, invites, code := GroupCapabilities(t.Context(), db.DB, tc.actor, true)
		if code != tc.want || len(db.Commands) != len(tc.steps) {
			t.Fatal(code, len(db.Commands))
		}
		if code == 200 {
			if slices.Contains(ops, "createAssets") || slices.Contains(ops, "createEvents") {
				t.Fatal(ops)
			}
			if tc.actor["workspaceGroupId"] != nil {
				if len(invites) != 0 || !slices.Contains(ops, "createCampaigns") || db.Commands[1].Lookup("query", "userId").StringValue() != "me" {
					t.Fatal(ops, invites)
				}
			} else if len(invites) != 2 || invites[0]["id"] != "a" || invites[1]["id"] != "b" {
				t.Fatal(invites)
			}
		}
	}
}

func TestMCPWorkspaceSelection(t *testing.T) {
	group := testdb.Rows("communityGroups", bson.M{"name": "Group", "policy": bson.M{"workspace": true}})
	member, fail := testdb.Rows("activityMembers", bson.M{"_id": "m"}), testdb.Failure()
	for _, tc := range []struct {
		steps []bson.D
		want  int
	}{
		{[]bson.D{testdb.Rows("communityGroups")}, 404},
		{[]bson.D{fail}, 500},
		{[]bson.D{testdb.Rows("communityGroups", bson.M{"lifecycleStatus": "deleted"})}, 403},
		{[]bson.D{testdb.Rows("communityGroups", bson.M{})}, 403},
		{[]bson.D{group, testdb.Rows("activityMembers")}, 403},
		{[]bson.D{group, fail}, 500},
		{[]bson.D{group, member, testdb.Rows("users")}, 409},
		{[]bson.D{group, member, fail}, 500},
		{[]bson.D{group, member, testdb.Rows("users", bson.M{"userId": "other"})}, 400},
		{[]bson.D{group, member, testdb.Rows("users", bson.M{"userId": "profile"})}, 200},
	} {
		db := testdb.Offline(t, tc.steps...)
		name, code := MCPWorkspace(t.Context(), db.DB, "profile", "account", "g")
		if code != tc.want || len(db.Commands) != len(tc.steps) || code == 200 && name != "Group" {
			t.Fatal(name, code)
		}
	}
}

func TestIntegrationStatistics(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	stats := globalStatistics{Genders: map[string]int64{"a": 2, "b": 3}, Daily: map[string]map[string]int64{}}
	for _, i := range []int{0, 6, 7, 29, 30} {
		stats.Daily[now.AddDate(0, 0, -i).Format(time.DateOnly)] = map[string]int64{"registrations": 1}
	}
	if got := stats.summary(now); got["activeProfiles"] != int64(5) || got["registrations7Days"] != int64(2) || got["registrations30Days"] != int64(4) {
		t.Fatal(got)
	}
	count := testdb.Rows("userReports", bson.M{"n": 2})
	for _, row := range []bson.D{testdb.Rows("adminStats"), testdb.Rows("adminStats", bson.M{"activeProfileGenders": bson.M{}})} {
		for i := -1; i < 3; i++ {
			steps := []bson.D{row, count, count}
			if i >= 0 {
				steps[i] = testdb.Failure()
			}
			db := testdb.Offline(t, steps...)
			got, reports, feedback, err := AdminStatistics(t.Context(), db.DB)
			if (err != nil) != (i >= 0) || err == nil && (reports != 2 || feedback != 2 || got["genders"] == nil) {
				t.Fatal(got, reports, feedback, err)
			}
		}
	}
}

func TestAccountSummaries(t *testing.T) {
	if _, _, err := AccountSummaries(t.Context(), testdb.Offline(t, testdb.Failure()).DB, "owner"); err == nil {
		t.Fatal("affiliate error")
	}
	code := bson.D{{Key: "ok", Value: 1}, {Key: "value", Value: bson.M{"code": "abc"}}}
	steps := []bson.D{code, testdb.Rows("affiliateRegistrations", bson.M{"n": 1}), testdb.Rows("affiliatePartners"), testdb.Rows("users"), testdb.Rows("exchangeRates"), testdb.Rows("payments")}
	for _, tc := range []struct {
		row  bson.D
		fail bool
		want int64
	}{
		{testdb.Failure(), true, 0},
		{testdb.Rows("integrationParticipantInvites", bson.M{"registered": "bad"}), true, 0},
		{testdb.Rows("integrationParticipantInvites"), false, 0},
		{testdb.Rows("integrationParticipantInvites", bson.M{"registered": 2, "imported": 3}), false, 2},
	} {
		db := testdb.Offline(t, append(steps, tc.row)...)
		link, participants, err := AccountSummaries(t.Context(), db.DB, "owner")
		if (err != nil) != tc.fail || len(db.Commands) != 7 || err == nil && (participants["registered"] != tc.want || link["url"] != "/entry?affiliate=abc") {
			t.Fatal(link, participants, err, len(db.Commands))
		}
		if db.Commands[6].Lookup("pipeline", "1", "$group", "_id").StringValue() != "$participantId" {
			t.Fatal(db.Commands[6])
		}
	}
}

func TestParticipantPrivacy(t *testing.T) {
	records := ParticipantRecords{}
	w := testdb.Written(1)
	db := testdb.Offline(t, w, w, w, testdb.Failure())
	if err := records.RemoveParticipantInvites(t.Context(), db.DB, "u"); err != nil {
		t.Fatal(err)
	}
	if err := records.RemoveExternalIDs(t.Context(), db.DB, "u"); err != nil {
		t.Fatal(err)
	}
	if err := records.RemoveExternalIDs(t.Context(), db.DB, "u"); err == nil {
		t.Fatal("purge error")
	}
	if len(db.Commands) != 4 || db.Commands[0].Lookup("deletes", "0", "q", "$or", "1", "claimedUserId").StringValue() != "u" || db.Commands[2].Lookup("deletes", "0", "q", "internalId").StringValue() != "u" {
		t.Fatal(db.Commands)
	}
}
