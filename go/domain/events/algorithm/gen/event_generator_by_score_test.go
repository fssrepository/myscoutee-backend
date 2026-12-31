package gen

import (
	"slices"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
)

func TestScoreAdvancementSkipsOpenSeatsAndCombinesUpdates(t *testing.T) {
	members := []dto.EventLeaderboardMember{{MemberID: "g-member-12"}, {MemberID: " "}, {MemberID: "b", MemberName: "Sam"}, {MemberID: "a", MemberName: "Sam"}, {MemberID: "c", MemberName: "Zoe"}}
	group := dto.EventLeaderboardGroup{GroupID: "g", AdvancePerGroup: 2, ScoreEntries: []dto.EventLeaderboardScoreEntry{
		{MemberID: "former", Value: 100}, {MemberID: "g-member-12", Value: 10}, {MemberID: " ", Value: 7}, {MemberID: "b", Value: 5}, {MemberID: "a", Value: 6}, {MemberID: "a", Value: -1}, {MemberID: "c", Value: 5},
	}}
	Generate(&group, members, "Score")
	if !slices.Equal(group.AdvancingMemberIDs, []string{"a", "b"}) || len(group.ScoreRows) != 5 || group.ScoreRows[2].MemberID != "a" || group.ScoreRows[2].Total != 5 || group.ScoreRows[2].Updates != 2 || group.ScoreRows[4].MemberID != "c" {
		t.Fatal(group)
	}
	for _, id := range []string{"g-member-", "g-member-:", "g-member--1", "other-member-1"} {
		if Placeholder("g", id) {
			t.Errorf("treated %q as open seat", id)
		}
	}
}

func TestFifaStandingsOnlyCountMatchesBetweenCurrentMembers(t *testing.T) {
	group := dto.EventLeaderboardGroup{AdvancePerGroup: 3, ScoreRows: []dto.EventLeaderboardScoreStandingRow{{MemberID: "previous"}}, FifaMatches: []dto.EventLeaderboardFifaMatch{
		{HomeMemberID: "a", AwayMemberID: "b", HomeScore: 3, AwayScore: 1},
		{HomeMemberID: "b", AwayMemberID: "a", HomeScore: 2, AwayScore: 2},
		{HomeMemberID: "a", AwayMemberID: "missing", HomeScore: 5},
		{HomeMemberID: "missing", AwayMemberID: "b", HomeScore: 5},
	}}
	Generate(&group, []dto.EventLeaderboardMember{{MemberID: "a"}, {MemberID: "b"}, {MemberID: "d"}, {MemberID: "c"}}, "FIFA")
	if len(group.ScoreRows) != 0 || !slices.Equal(group.AdvancingMemberIDs, []string{"a", "b", "c"}) || len(group.FifaRows) != 4 {
		t.Fatal(group)
	}
	a, b := group.FifaRows[0], group.FifaRows[1]
	if a.Played != 2 || a.Wins != 1 || a.GoalDiff != 2 || a.Points != 4 || a.GoalsFor != 5 || b.Losses != 1 || b.Draws != 1 || b.Points != 1 || b.GoalsAgainst != 5 || b.GoalDiff != -2 {
		t.Fatal(a, b)
	}
	for _, better := range []dto.EventLeaderboardFifaStandingRow{{GoalDiff: 1}, {GoalsFor: 1}, {MemberName: "Ada"}} {
		if CompareFifa(better, dto.EventLeaderboardFifaStandingRow{MemberName: "Zoe"}) >= 0 {
			t.Error(better)
		}
	}
}
