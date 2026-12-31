package service

import (
	"math"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/accounts/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestGameCardsSeparateSinglesAndFriendsInCommon(t *testing.T) {
	s := gameStack{viewer: "me", users: map[string]bson.M{
		"me": {}, "friend": {"name": "Sam", "affinity": 5.0}, "other": {"name": "Ben", "affinity": 2.0},
		"alice": {"name": "Alice", "affinity": 4.0}, "new": {"name": "New"}, "rated": {},
	}, neighbors: map[string]map[string]bool{"me": {"friend": true, "other": true}, "alice": {"other": true, "friend": true}},
		rated: map[string]bool{"rated": true}, events: map[string]string{gamePair("me", "friend"): "Workshop"}}
	ids := []string{"new", "alice", "rated"}
	var got []rankedCard
	collect := func(c dto.UserGameSocialCard, score float64) { got = append(got, rankedCard{c, score}) }
	s.suggestions("single", ids, "", "", "", collect)
	if len(got) != 1 || got[0].card.UserID != "new" {
		t.Fatalf("single %+v", got)
	}
	got = nil
	s.suggestions("friends-in-common", ids, "alice", "sam", "", collect)
	if len(got) != 1 {
		t.Fatalf("mutual contacts %+v", got)
	}
	c := got[0].card
	if c.UserID != "alice" || *c.BridgeCount != 2 || *c.BridgeUserID != "friend" || *c.EventName != "Workshop" || got[0].score != 2000009 {
		t.Fatalf("bridge %+v", got[0])
	}
	got = nil
	s.suggestions("friends-in-common", ids, "alice", "ben", "", collect)
	if len(got) != 0 {
		t.Fatal("ignored right-hand filter")
	}
}

func TestGameCardsExcludeBlockedBridgeAndPair(t *testing.T) {
	viewer := bson.M{"userId": "me", "name": "me", "profileStatus": "public", "homeGameRateProjectionVersion": 1, "homeGameRatedUserIds": bson.A{}, "homeGameRatedPairKeys": bson.A{}}
	db := testdb.Offline(t, testdb.Rows("users", viewer,
		bson.M{"userId": "a", "name": "a", "profileStatus": "public", "blockedUserIds": bson.A{"b"}},
		bson.M{"userId": "b", "name": "b", "profileStatus": "public", "affinity": 99},
		bson.M{"userId": "c", "name": "c", "profileStatus": "public"}),
		testdb.Rows("userFriendships", bson.M{"leftUserId": "me", "rightUserId": "b"}, bson.M{"leftUserId": "me", "rightUserId": "c"},
			bson.M{"leftUserId": "b", "rightUserId": "a"}, bson.M{"leftUserId": "c", "rightUserId": "a"}))
	s, err := loadGameStack(t.Context(), db.DB, viewer, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(db.Commands) != 2 || s.users["a"]["blockedUserIds"] != nil || !s.pairs[gamePair("b", "a")] {
		t.Fatal("missing exclusion, leaked private data or extra read")
	}
	var cards []dto.UserGameSocialCard
	s.suggestions("friends-in-common", []string{"a"}, "", "", "", func(c dto.UserGameSocialCard, _ float64) { cards = append(cards, c) })
	if len(cards) != 1 || *cards[0].BridgeUserID != "c" || *cards[0].BridgeCount != 1 {
		t.Fatalf("bridges: %+v", cards)
	}
}

func TestPairSuggestionsExcludeExistingAndRatedPairs(t *testing.T) {
	s := gameStack{viewer: "me", users: map[string]bson.M{"me": {}, "a": {"gender": "man", "affinity": 3.0}, "b": {"gender": "woman", "affinity": 2.0}, "c": {}},
		neighbors: map[string]map[string]bool{"a": {"c": true}, "c": {"a": true}}, pairs: map[string]bool{gamePair("b", "c"): true}}
	for _, mode := range []string{"separated-friends", "pair"} {
		var got []dto.UserGameSocialCard
		s.suggestPairs(mode, []string{"c", "b", "a"}, "", "", "", func(c dto.UserGameSocialCard, _ float64) { got = append(got, c) })
		if len(got) != 1 || gamePair(got[0].UserID, *got[0].SecondaryUserID) != "a:b" {
			t.Fatalf("%s %+v", mode, got)
		}
		if mode == "separated-friends" && (*got[0].BridgeCount != 2 || *got[0].EventName != "Separated friends") {
			t.Fatal("missing social context")
		}
	}
}

func TestGameCardRankingHandlesInvalidScoresAndTies(t *testing.T) {
	for _, n := range []float64{-1, math.Inf(1), math.NaN()} {
		if gameAffinity(bson.M{"affinity": n}) != 0 {
			t.Fatalf("invalid affinity %v", n)
		}
	}
	a, b := rankedCard{dto.UserGameSocialCard{ID: "a"}, 1}, rankedCard{dto.UserGameSocialCard{ID: "b"}, 1}
	if compareGameCards(a, b) >= 0 || compareGameCards(b, a) <= 0 {
		t.Fatal("ties must break by ID")
	}
	b.score = 2
	if compareGameCards(a, b) <= 0 {
		t.Fatal("higher score sorted last")
	}
}

func TestGameCardsSelectedFriends(t *testing.T) {
	viewer := cardUser("me", 0)
	viewer["homeGameRateProjectionVersion"] = 1
	viewer["homeGameRatedUserIds"] = bson.A{}
	viewer["homeGameRatedPairKeys"] = bson.A{}
	users := accountRows(viewer, cardUser("sam", 5), cardUser("ben", 2), cardUser("joe", 1), cardUser("alice", 6))
	edge := func(a, b string) bson.M { return bson.M{"leftUserId": a, "rightUserId": b} }
	edges := accountRows(edge("me", "sam"), edge("me", "ben"), edge("me", "joe"), edge("sam", "alice"), edge("ben", "alice"), edge("joe", "ben"))
	query := func(mode string, ids ...string) dto.UserGameCardsQueryResponse {
		db := testdb.Offline(t, users, edges)
		result, err := QueryCards(t.Context(), db.DB, viewer, dto.UserGameCardsQueryRequest{Mode: mode, FriendUserIDs: ids})
		if err != nil || len(db.Commands) != 2 {
			t.Fatal(err, db.Commands)
		}
		return result
	}
	const single, pair = "friends-in-common", "separated-friends"
	if query("outside-network", "ben").FilterCount != query("outside-network").FilterCount {
		t.Fatal("outside pairs should ignore friend selections")
	}
	db := testdb.Offline(t, users, edges)
	filtered, err := QueryCards(t.Context(), db.DB, viewer, dto.UserGameCardsQueryRequest{
		Mode: pair, FriendUserIDs: []string{"sam"}, FilterPreferences: &dto.UserGameFilterPreferences{AgeMin: new(int32(30))},
	})
	if err != nil || filtered.FilterCount != 0 {
		t.Fatal(filtered, err)
	}
	got := query(single, "ben")
	if got.FilterCount != 1 || *got.SocialCards[0].BridgeUserID != "ben" || *got.SocialCards[0].BridgeCount != 2 {
		t.Fatal(got)
	}
	if query(single, "joe").FilterCount != 0 || query(single, "alice").FilterCount != 0 || query(single, "sam", "ben").FilterCount != 0 {
		t.Fatal("unexpected common friend")
	}
	if query(pair, "ben", "joe").FilterCount != 0 || query(pair, "sam", "alice").FilterCount != 0 || query(pair, "sam", "ben", "joe").FilterCount != 0 {
		t.Fatal("invalid pair")
	}
	if query(pair, "sam").FilterCount != 2 || query(pair, "ben").FilterCount != 1 {
		t.Fatal("one selected friend")
	}
	for _, ids := range [][]string{{"ben", "sam"}, {"sam", "ben"}} {
		got = query(pair, ids...)
		if got.FilterCount != 1 || got.SocialCards[0].UserID != "sam" || *got.SocialCards[0].SecondaryUserID != "ben" {
			t.Fatal(got)
		}
	}
}
