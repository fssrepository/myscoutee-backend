package service

import (
	"slices"
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/domain/accounts/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func cardUser(id string, affinity float64) bson.M {
	return bson.M{"userId": id, "name": id, "profileStatus": "public", "age": 25, "affinity": affinity}
}
func TestGameStackFallback(t *testing.T) {
	if got, err := loadGameStack(t.Context(), nil, nil, true); err != nil || len(got.users) != 0 {
		t.Fatal(got, err)
	}
	viewer := cardUser("v", 0)
	users := accountRows(viewer, cardUser("a", 1), cardUser("b", 2), bson.M{"gameSettings": bson.M{"enabled": false}}, bson.M{"operator": true})
	edge := func(a, b, event string, at int64) bson.M {
		return bson.M{"leftUserId": a, "rightUserId": b, "lastEventName": event, "lastMetAt": time.Unix(at, 0)}
	}
	edges := accountRows(edge("a", "a", "self", 1), edge("x", "a", "missing", 1), edge("v", "x", "missing", 1), edge("a", "v", "first", 2), edge("a", "v", "old", 1), edge("v", "a", "new", 3))
	pair := func(a, b string) bson.M {
		return bson.M{"mode": "pair", "relatedUserId": a, "secondaryRelatedUserId": b}
	}
	exclusions := accountRows(bson.M{}, pair("", "b"), pair("a", ""), pair("a", "a"), pair("b", "a"))
	weights := accountRows(bson.M{"leftUserId": "v", "rightUserId": "a", "edgeWeight": 0.4})
	rates := accountRows(bson.M{"ownerUserId": "v", "relatedUserId": "a", "createdDate": "2025-01-01T00:00:00Z"})
	events := accountRows(bson.M{"acceptedMemberUserIds": bson.A{"v", "b", "unknown"}, "startAtIso": "2024-01-01T00:00:00Z"})
	db := testdb.Offline(t, users, edges, exclusions, weights, rates, events)
	s, err := loadGameStack(t.Context(), db.DB, viewer, true)
	if err != nil || len(s.users) != 3 || s.events["a:v"] != "new" || !s.neighbors["v"]["a"] || !s.rated["a"] || !s.rated["b"] || !s.pairs["a:b"] || len(s.pairs) != 1 || s.weights["a"] != 0.4 || s.latest["v"] <= s.latest["b"] || s.latest["b"] == 0 || len(s.latest) != 3 {
		t.Fatal(s, err)
	}
	if err = s.activity(t.Context(), brokenAccountRow(t, events), nil, true); err == nil {
		t.Fatal("decode failure")
	}
	empty := accountRows()
	history := accountRows(bson.M{"userId": "v", "actionAtIso": "2026-01-01T00:00:00Z"})
	steps := []bson.D{users, edges, exclusions, weights, rates, empty, history, empty}
	for i := range steps {
		trial := append(slices.Clone(steps[:i]), testdb.Failure())
		db := testdb.Offline(t, trial...)
		if _, err := QueryCards(t.Context(), db.DB, viewer, dto.UserGameCardsQueryRequest{}); err == nil || len(db.Commands) != len(trial) {
			t.Fatal(i, err, db.Commands)
		}
	}
	db = testdb.Offline(t, steps...)
	if got, err := QueryCards(t.Context(), db.DB, viewer, dto.UserGameCardsQueryRequest{}); err != nil || got.FilterCount != 0 {
		t.Fatal(got, err)
	}
}

func TestGameCardsPaging(t *testing.T) {
	viewer := cardUser("v", 0)
	viewer["homeGameRateProjectionVersion"] = 1
	viewer["homeGameRatedUserIds"] = bson.A{"rated"}
	viewer["homeGameRatedPairKeys"] = bson.A{"nonsense", ":a", "b:", "a:b"}
	viewer["locationCoordinates"] = bson.M{"latitude": 1, "longitude": 2}
	a, b, c, d := cardUser("a", 4), cardUser("b", 3), cardUser("c", 2), cardUser("d", 1)
	a["locationCoordinates"] = viewer["locationCoordinates"]
	b["gender"] = "woman"
	c["gender"] = "woman"
	friend := cardUser("f", 2)
	friend["profileStatus"] = "friends only"
	rated := cardUser("rated", 5)
	rated["gender"] = "woman"
	users := accountRows(viewer, a, b, c, d, friend, rated, cardUser("x", 2), cardUser("y", 2))
	edge := func(a, b string) bson.M { return bson.M{"leftUserId": a, "rightUserId": b} }
	friends := accountRows(edge("v", "x"), edge("v", "y"), edge("x", "d"), edge("y", "d"), edge("c", "b"))
	empty := accountRows()
	query := func(q dto.UserGameCardsQueryRequest) dto.UserGameCardsQueryResponse {
		db := testdb.Offline(t, users, friends, empty, empty, accountRows(bson.M{"acceptedMemberUserIds": bson.A{"b"}, "startAtIso": "2025-01-01T00:00:00Z"}), empty)
		got, err := QueryCards(t.Context(), db.DB, viewer, q)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	q := dto.UserGameCardsQueryRequest{PageSize: new(int32(1)), Cursor: "0", FilterPreferences: &dto.UserGameFilterPreferences{}}
	got := query(q)
	if got.FilterCount != 3 || got.NextCursor == nil || *got.NextCursor != "1" || !slices.Equal(got.CardUserIDs, []string{"a"}) {
		t.Fatal(got)
	}
	q.Cursor = *got.NextCursor
	if got = query(q); !slices.Equal(got.CardUserIDs, []string{"b"}) {
		t.Fatal(got)
	}
	q.ExcludedCardUserIDs = []string{"a"}
	if got = query(q); got.FilterCount != 3 || !slices.Equal(got.CardUserIDs, []string{"b"}) {
		t.Fatal(got)
	}
	q.FilterPreferences.AgeMin = new(int32(30))
	if got = query(q); got.FilterCount != 0 {
		t.Fatal(got)
	}
	q = dto.UserGameCardsQueryRequest{Mode: "friends-in-common"}
	if got = query(q); len(got.SocialCards) != 1 || *got.SocialCards[0].BridgeUserID != "y" || len(got.Users) != 2 {
		t.Fatal(got)
	}
	q.LeftQuery = "no match"
	if got = query(q); got.FilterCount != 0 {
		t.Fatal(got)
	}
	q = dto.UserGameCardsQueryRequest{Mode: "separated-friends"}
	if got = query(q); got.FilterCount != 1 || len(got.Users) != 2 {
		t.Fatal(got)
	}
	q = dto.UserGameCardsQueryRequest{Mode: "outside-network"}
	got = query(q)
	if len(got.Users) != 5 || len(got.SocialCards) != 8 {
		t.Fatal(len(got.Users), got.SocialCards)
	}
	for _, card := range got.SocialCards {
		if card.ID == "outside-network:v:a:b" || card.ID == "outside-network:v:b:c" {
			t.Fatal(card)
		}
	}
	for _, side := range []*string{&q.LeftQuery, &q.RightQuery} {
		*side = "no match"
		if got = query(q); got.FilterCount != 0 {
			t.Fatal(got)
		}
		*side = ""
	}
}

func TestGameBridgeAndFilters(t *testing.T) {
	s := gameStack{users: map[string]bson.M{"a": cardUser("a", 1), "b": cardUser("b", 1), "c": cardUser("c", 2)}}
	if s.selectBridge("a", "") != "a" || s.selectBridge("b", "a") != "b" || s.selectBridge("a", "b") != "b" || s.selectBridge("c", "a") != "c" || s.selectBridge("b", "c") != "c" {
		t.Fatal("unstable bridge ordering")
	}
	u := bson.M{"traitLabel": "The Empath", "profileDetails": bson.A{bson.M{"rows": bson.A{bson.M{"labelKey": "profile.gender", "value": "woman"}, bson.M{"labelKey": "profile.gender", "value": "man"}}}}}
	if !matchesGameFilters(u, &dto.UserGameFilterPreferences{TraitLabels: []string{"empath"}, Genders: []string{"woman"}}) {
		t.Fatal("first gender or alias lost")
	}
	for _, p := range []dto.UserGameFilterPreferences{{Physiques: []string{"athletic"}}, {Horoscopes: []string{"leo"}}, {Languages: []string{"en"}}, {TraitLabels: []string{"other"}}} {
		if matchesGameFilters(u, &p) {
			t.Fatal(p)
		}
	}
}
