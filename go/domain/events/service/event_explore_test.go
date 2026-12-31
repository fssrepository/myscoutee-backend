package service

import (
	"context"
	"errors"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func eventListReads(failure string) EventListReads {
	fault := func(step string) error {
		if step == failure {
			return errors.New(step)
		}
		return nil
	}
	return EventListReads{
		CardStates: func(context.Context, *mongo.Database, string, []string) (map[string]string, map[string]string, error) {
			return map[string]string{"checkout": "pending"}, map[string]string{"a": "payment"}, fault("cards")
		},
		Weights: func(context.Context, *mongo.Database, string) (map[string]float64, error) {
			return map[string]float64{"friend": 2}, fault("weights")
		},
		PendingJoins: func(context.Context, *mongo.Database, string, []string) (map[string]bool, error) {
			return map[string]bool{"unpaid": true}, fault("joins")
		},
	}
}

func eventDistinct(ids ...string) bson.D {
	return bson.D{{Key: "ok", Value: 1}, {Key: "values", Value: append([]string{}, ids...)}}
}

func TestExploreFollowedOnly(t *testing.T) {
	user := bson.M{"userId": "u", "following": bson.M{"organizerIds": bson.A{"host"}}}
	rows := eventRows(bson.M{"sourceId": "recent", "creatorUserId": "host", "startAtIso": "2099-01-01T10:00:00Z"}, bson.M{"sourceId": "past", "creatorUserId": "host", "startAtIso": "2000-01-01T10:00:00Z"}, bson.M{"sourceId": "other", "creatorUserId": "other", "startAtIso": "2099-01-01T10:00:00Z"})
	db := testdb.Offline(t, eventDistinct(), rows, eventRows(), eventRows(), eventRows(), eventRows())
	result, status := eventListReads("").Explore(t.Context(), db.DB, user, dto.EventsExploreQuery{FollowedOnly: new(true)})
	if unfiltered, ok := result.([]dto.Event); ok {
		var ids []string
		for _, event := range unfiltered {
			ids = append(ids, listParam(event.ID))
		}
		t.Fatalf("unfiltered events %v", ids)
	}
	page, ok := result.(bson.M)
	if !ok || status != 200 || page["total"] != 1 || listParam(page["records"].([]dto.Event)[0].ID) != "recent" {
		t.Fatalf("followed only got %T, status %v, total %v", result, status, page["total"])
	}
}

func TestExploreFollowedOrganizerSelection(t *testing.T) {
	user := bson.M{"userId": "u", "following": bson.M{"organizerIds": bson.A{"host", "second"}}}
	event := func(id string) bson.M {
		return bson.M{"sourceId": id, "creatorUserId": id, "startAtIso": "2099-01-01T10:00:00Z"}
	}
	for _, tc := range []struct {
		selected []string
		total    int
	}{{nil, 2}, {[]string{"second", "other"}, 1}, {[]string{"other"}, 0}} {
		db := testdb.Offline(t, eventDistinct(), eventRows(event("host"), event("second"), event("other")), eventRows(), eventRows(), eventRows(), eventRows())
		result, status := eventListReads("").Explore(t.Context(), db.DB, user, dto.EventsExploreQuery{
			FollowedOnly: new(true), FollowedOrganizerIDs: tc.selected, Limit: new(int32(1)),
		})
		page, ok := result.(bson.M)
		if !ok || status != 200 || page["total"] != tc.total {
			t.Fatalf("selection %v: status %v, page %v", tc.selected, status, result)
		}
		if tc.total == 1 && listParam(page["records"].([]dto.Event)[0].ID) != "second" {
			t.Fatal("only the chosen, still followed organizer should match")
		}
	}
}

func TestExploreFilters(t *testing.T) {
	user := bson.M{"userId": "u"}
	hidden, none, fail := eventDistinct(), eventRows(), testdb.Failure()
	friend := eventRows(bson.M{"leftUserId": "friend", "rightUserId": "u"})
	members := eventRows(bson.M{"ownerId": "joined", "status": "accepted"}, bson.M{"ownerId": "checkout", "status": "pending"})
	records := eventRows(bson.M{"sourceId": "self", "creatorUserId": "u"}, bson.M{"sourceId": "hidden", "visibility": "Invitation only"}, bson.M{"sourceId": "managed"}, bson.M{"sourceId": "joined"}, bson.M{"sourceId": "checkout", "creatorUserId": "friend", "topics": bson.A{"Sport"}}, bson.M{"sourceId": "other", "mode": "Mingle"}, bson.M{"sourceId": "excluded"},
		bson.M{"sourceId": "wrong topic", "creatorUserId": "friend"}, bson.M{"sourceId": "stranger"}, bson.M{"sourceId": "full", "creatorUserId": "friend", "full": true}, bson.M{"sourceId": "member", "acceptedMemberUserIds": bson.A{"friend"}, "topics": bson.A{"#spórt"}}, bson.M{"sourceId": "member", "activity": 1, "acceptedMemberUserIds": bson.A{"friend"}, "topics": bson.A{"Sport"}}, bson.M{"sourceId": "member"})
	managed := eventRows(bson.M{"sourceId": "managed"})
	invalid := eventRows(bson.M{"sourceId": "bad", "pricing": "bad"})
	plain := dto.EventsExploreQuery{}
	paged := dto.EventsExploreQuery{Order: new("most-relevant")}
	for _, tc := range []struct {
		name   string
		q      dto.EventsExploreQuery
		steps  []bson.D
		status int
	}{
		{"invalid", dto.EventsExploreQuery{Mode: new("Other")}, nil, 400},
		{"blocks", plain, []bson.D{fail}, 503},
		{"events", plain, []bson.D{hidden, fail}, 503},
		{"members", plain, []bson.D{hidden, records, fail}, 503},
		{"watches", plain, []bson.D{hidden, records, members, fail}, 503},
		{"cards", plain, []bson.D{hidden, records, members, none}, 503},
		{"friends", plain, []bson.D{hidden, records, members, none, fail}, 503},
		{"admin", plain, []bson.D{hidden, records, members, none, friend, fail}, 503},
		{"full mapping", plain, []bson.D{hidden, invalid, none, none, none, none}, 503},
		{"page mapping", paged, []bson.D{hidden, invalid, none, none, none, none}, 503},
		{"weights", paged, []bson.D{hidden, records, members, none, friend, managed}, 503},
		{"plain", plain, []bson.D{hidden, records, members, none, friend, managed}, 200},
		{"selected", dto.EventsExploreQuery{Mode: new("Casual"), FollowedOnly: new(false), Order: new("most-relevant"), Topic: new("#sport"), OpenSpotsOnly: new(true), FriendsOnly: new(true), Limit: new(int32(1)), ExcludedSourceIDs: &[]string{"excluded"}}, []bson.D{hidden, records, members, none, friend, managed}, 200},
		{"ties", dto.EventsExploreQuery{FriendsOnly: new(false), OpenSpotsOnly: new(false)}, []bson.D{hidden, records, members, none, friend, managed}, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			result, status := eventListReads(tc.name).Explore(t.Context(), db.DB, user, tc.q)
			if status != tc.status || len(db.Commands) != len(tc.steps) {
				t.Fatal(status, len(db.Commands))
			}
			if tc.name == "plain" && len(result.([]dto.Event)) != 7 {
				t.Fatal(len(result.([]dto.Event)))
			}
			if tc.name == "selected" {
				page := result.(bson.M)
				if page["total"] != 2 || listParam(page["records"].([]dto.Event)[0].ID) != "checkout" || page["nextCursor"] == nil {
					t.Fatal(page)
				}
			}
			if tc.name == "ties" && listParam(result.(bson.M)["records"].([]dto.Event)[0].ID) != "checkout" {
				t.Fatal(result)
			}
		})
	}
}

func TestExploreKeys(t *testing.T) {
	for _, q := range []dto.EventsExploreQuery{{FriendsOnly: new(true)}, {OpenSpotsOnly: new(true)}, {View: new("list")}, {Cursor: new("a")}, {Mode: new("Tournament")}, {Topic: new("x")}, {ExcludedSourceIDs: &[]string{"e"}}} {
		if !explorePaged(q) {
			t.Error(q)
		}
	}
	if explorePaged(dto.EventsExploreQuery{ExcludedSourceIDs: &[]string{}}) {
		t.Error("empty exclusions")
	}
	row := bson.M{"distanceKm": 2, "affinity": 5, "rating": 3.5, "boost": 2, "startAtIso": "1970-01-01T00:00:01Z"}
	for _, tc := range []struct {
		order    string
		distance bool
		want     [4]int64
	}{
		{"past-events", false, [4]int64{0, 0, -1000, 2000}},
		{"nearby", false, [4]int64{1, 0, 2000, 1000}},
		{"top-rated", false, [4]int64{1, 0, -350, 1000}},
		{"most-relevant", false, [4]int64{1, 0, -1999500, 1000}},
		{"", false, [4]int64{1, 0, 1000, 2000}},
		{"past-events", true, [4]int64{2000, 0, -1000, 5}},
		{"top-rated", true, [4]int64{2000, 1, -350, 1000}},
		{"most-relevant", true, [4]int64{2000, 1, -1999500, 1000}},
		{"", true, [4]int64{2000, 1, 1000, 5}},
	} {
		if key := exploreKey(row, nil, nil, 2000, tc.order, tc.distance); key != tc.want {
			t.Error(tc, key)
		}
	}
	if key := exploreKey(row, nil, nil, 0, "", false); key[0] != 0 {
		t.Fatal(key)
	}
}
