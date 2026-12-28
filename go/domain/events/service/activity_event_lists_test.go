package service

import (
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"slices"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestEventListPrefersOwnerThenLargerRosterAndPaginatesTies(t *testing.T) {
	row := func(source, owner, start string, n int) bson.M {
		return bson.M{"sourceId": source, "ownerUserId": owner, "creatorUserId": "host", "startAtIso": start, "acceptedMembers": n}
	}
	const date = "2026-12-24T11:00:00Z"
	rows := preferredListRows([]bson.M{
		row("b", "guest", date, 100), row("a", "host", date, 1), row("b", "host", date, 3),
		row("c", "host", "2026-12-25T10:00:00Z", 2), row("a", "host", date, 4),
	})
	slices.SortFunc(rows, eventOrder)
	if !slices.Equal(listIDs(rows), []string{"a", "b", "c"}) || rows[0]["acceptedMembers"] != 4 || rows[1]["acceptedMembers"] != 3 {
		t.Fatal(rows)
	}
	page, next := eventWindow(rows, 2, "")
	if next == nil || !slices.Equal(listIDs(page), []string{"a", "b"}) {
		t.Fatal(page, next)
	}
	for _, cursor := range []string{"b", *next} {
		tail, after := eventWindow(rows, 2, cursor)
		if !slices.Equal(listIDs(tail), []string{"c"}) || after != nil {
			t.Fatal(tail, after)
		}
	}
	if end, after := eventWindow(rows, 2, "c"); len(end) != 0 || after != nil {
		t.Fatal("repeated end of list")
	}
}

func TestVisibleInEventListHonorsAudienceAndRootStatus(t *testing.T) {
	for _, tc := range []struct {
		name string
		row  bson.M
		want bool
	}{
		{"active", bson.M{"status": "A"}, true},
		{"draft", bson.M{"status": "DR"}, false},
		{"trashed", bson.M{"status": "T"}, false},
		{"slot", bson.M{"generated": true}, false},
		{"tournament room", bson.M{"eventType": "tournament-room"}, false},
		{"invitation", bson.M{"creatorUserId": "friend", "visibility": "Invitation only"}, false},
		{"friend", bson.M{"creatorUserId": "friend", "visibility": "Friends only"}, true},
		{"other", bson.M{"creatorUserId": "unknown", "visibility": "Friends only"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if visibleInList(tc.row, map[string]bool{"friend": true}) != tc.want {
				t.Fatal(tc.row)
			}
		})
	}
}

func TestLeaderboardIncludesHistoricalSeatsAndKeepsSignedScores(t *testing.T) {
	known := []rankingPlayer{{MemberID: "player", MemberName: "Name"}}
	entries := []bson.M{
		{"_id": "first", "entryType": "score", "scoreValue": int64(-4), "memberId": "former", "createdAtIso": "2026-12-01T10:00:00Z"},
		{"_id": "next", "entryType": "score", "scoreValue": 3.0, "memberId": "player", "createdAtIso": "2026-12-01T12:00:00Z"},
		{"_id": "match", "entryType": "fifa", "homeMemberId": "player", "awayMemberId": "opponent", "homeScore": int32(1), "awayScore": 2},
	}
	players := fillSeats(known, "team", 4, entries)
	if len(known) != 1 || len(players) != 4 || players[0].MemberName != "Name" || players[1].MemberID != "former" || players[2].MemberID != "opponent" || players[3].MemberName != "-----" {
		t.Fatal(players)
	}
	var group rankingGroup
	loadScores(&group, entries)
	if len(group.ScoreEntries) != 2 || group.ScoreEntries[0].ID != "next" || group.ScoreEntries[1].Value != -4 || group.ScoreEntries[0].CreatedAtMs <= group.ScoreEntries[1].CreatedAtMs {
		t.Fatal(group.ScoreEntries)
	}
	if len(group.FifaMatches) != 1 || group.FifaMatches[0].HomeScore != 1 || group.FifaMatches[0].AwayScore != 2 {
		t.Fatal(group.FifaMatches)
	}
	loadScores(&group, nil)
	if len(group.ScoreEntries)+len(group.FifaMatches) != 0 {
		t.Fatal("kept old results")
	}
}

func TestExploreExcludesBlockedOrganizersBeforeLoadingEvents(t *testing.T) {
	user := bson.M{"userId": "viewer", "blockedUserIds": bson.A{"out"}}
	db := testdb.Offline(t, bson.D{{Key: "ok", Value: 1}, {Key: "values", Value: bson.A{"in"}}}, testdb.Failure())
	_, _, err := newEventList(user, EventListReads{}).exploreRows(t.Context(), db.DB, true, false)
	if err == nil || len(db.Commands) != 2 {
		t.Fatal(err, db.Commands)
	}
	omit := db.Commands[1].Lookup("filter", "creatorUserId", "$nin").Array()
	if omit.Index(0).StringValue() != "in" || omit.Index(1).StringValue() != "out" {
		t.Fatal(omit)
	}
	if hidden, err := organizerHidden(t.Context(), db.DB, user, "out"); err != nil || !hidden || len(db.Commands) != 2 {
		t.Fatal("outgoing block should not need a read")
	}
	reverse := testdb.Offline(t, testdb.Rows("users", bson.M{"userId": "in"}))
	hidden, err := organizerHidden(t.Context(), reverse.DB, user, "in")
	if !hidden || err != nil || reverse.Commands[0].Lookup("filter", "blockedUserIds").StringValue() != "viewer" {
		t.Fatal(err, reverse.Commands)
	}
}
