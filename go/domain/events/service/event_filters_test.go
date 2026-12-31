package service

import (
	"github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
	"slices"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestEventMembershipFilters(t *testing.T) {
	u := bson.M{"userId": "u"}
	rows := eventRows(bson.M{"sourceId": "active"}, bson.M{"sourceId": "unpaid", "ticketing": true}, bson.M{"sourceId": "paid", "ticketing": true}, bson.M{"sourceId": "join"}, bson.M{"sourceId": "invite", "invitedMemberUserIds": bson.A{"u"}},
		bson.M{"sourceId": "legacy", "acceptedMemberUserIds": bson.A{"u"}}, bson.M{"sourceId": "request", "pendingRequestMemberUserIds": bson.A{"u"}}, bson.M{"sourceId": "inactive"},
		bson.M{"sourceId": "gone", "status": "T", "ownerUserId": "u"}, bson.M{"sourceId": "blocked", "status": "B"}, bson.M{"sourceId": "review", "status": "UR"},
		bson.M{"sourceId": "my", "creatorUserId": "u", "ownerUserId": "u"}, bson.M{"sourceId": "my-review", "creatorUserId": "u", "ownerUserId": "u", "status": "UR"}, bson.M{"sourceId": "my-blocked", "creatorUserId": "u", "ownerUserId": "u", "status": "B"})
	var members []bson.M
	for _, id := range []string{"active", "paid", "unpaid", "blocked", "review"} {
		members = append(members, bson.M{"ownerId": id, "status": "accepted"})
	}
	for _, id := range []string{"join", "invite"} {
		members = append(members, bson.M{"ownerId": id, "status": "pending"})
	}
	for _, id := range []string{"legacy", "request", "inactive"} {
		members = append(members, bson.M{"ownerId": id, "status": "I"})
	}
	members = append(members, bson.M{"ownerId": "gone", "status": "deleted"}, bson.M{"ownerId": "ignore", "status": "removed"})
	invited := eventRows(bson.M{"sourceId": "invite", "invitedMemberUserIds": bson.A{"u"}}, bson.M{"sourceId": "join", "invitedMemberUserIds": bson.A{"u"}})
	none, fail := eventRows(), testdb.Failure()
	main := []bson.D{rows, eventRows(members...), none}
	for _, tc := range []struct {
		name, kind string
		steps      []bson.D
		fail       bool
		want       []string
	}{
		{"active", "active", main, false, []string{"active", "legacy", "paid"}},
		{"pending", "pending", main, false, []string{"blocked", "join", "my-blocked", "my-review", "request", "review", "unpaid"}},
		{"joins", "active", main, true, nil},
		{"all error", "all", slices.Concat(main, []bson.D{fail}), true, nil},
		{"all", "all", slices.Concat(main, []bson.D{invited}), false, []string{"active", "blocked", "invite", "join", "legacy", "my", "my-blocked", "my-review", "paid", "request", "review", "unpaid"}},
		{"invitations", "invitations", []bson.D{rows, invited}, false, []string{"invite", "join"}},
		{"trash", "trash", main, false, []string{"gone"}},
		{"drafts", "drafts", []bson.D{rows}, false, []string{"my-blocked", "my-review"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			result, err := newEventList(u, eventListReads(tc.name)).filtered(t.Context(), db.DB, dto.EventsFilterRequest{Filter: &tc.kind})
			ids := listIDs(result)
			slices.Sort(ids)
			if (err != nil) != tc.fail || !slices.Equal(ids, tc.want) || len(db.Commands) != len(tc.steps) {
				t.Fatal(ids, err, len(db.Commands))
			}
		})
	}
}

func TestWatchedEventFilter(t *testing.T) {
	watches := eventRows(bson.M{}, bson.M{"eventId": "e"}, bson.M{"eventId": "hidden"})
	rows := eventRows(bson.M{"sourceId": "unwatched"}, bson.M{"sourceId": "e", "creatorUserId": "a", "ownerUserId": "a", "acceptedMembers": 2})
	extra := eventRows(bson.M{"sourceId": "e", "acceptedMembers": 9}, bson.M{"sourceId": "e", "creatorUserId": "a", "ownerUserId": "a", "acceptedMembers": 1}, bson.M{"sourceId": "hidden", "visibility": "Invitation only"}, bson.M{"sourceId": "slot", "generated": true}, bson.M{"sourceId": "trash", "status": "T"})
	none := eventRows()
	for _, tc := range []struct {
		steps []bson.D
		fail  bool
		size  int
	}{
		{[]bson.D{none, none, none}, false, 0},
		{[]bson.D{rows, none, watches, extra, testdb.Failure()}, true, 0},
		{[]bson.D{rows, none, watches, extra, none}, false, 1},
	} {
		db := testdb.Offline(t, tc.steps...)
		result, err := newEventList(bson.M{"userId": "u"}, EventListReads{}).filtered(t.Context(), db.DB, dto.EventsFilterRequest{Filter: new("watchlist")})
		if (err != nil) != tc.fail || len(result) != tc.size || len(result) > 0 && result[0]["acceptedMembers"] != int32(2) {
			t.Fatal(result, err)
		}
	}
}

func TestEventFiltersAndSort(t *testing.T) {
	ctx := t.Context()
	user := bson.M{"userId": "u"}
	reads := eventListReads("")
	row := func(id, at string, dist, boost int) bson.M {
		return bson.M{"sourceId": id, "ownerUserId": "u", "admins": bson.A{"u"}, "startAtIso": at, "distanceKm": dist, "boost": boost, "campaignId": "c"}
	}
	a, b, c := row("a", "2099-01-02T10:00", 2, 3), row("b", "2099-01-02T11:00", 2, 1), row("c", "2099-01-02T11:00", 1, 1)
	rows := eventRows(a, b, c, row("d", "2099-01-03", 1, 0), row("e", "2099-01-01", 1, 0), row("f", "2001-01-01", 0, 0), row("g", "2002-01-01", 0, 0), row("h", "2002-01-01T10:00", 0, 0))
	for _, tc := range []struct {
		name string
		q    dto.EventsFilterRequest
		want []string
	}{
		{"month", dto.EventsFilterRequest{View: new("month"), RangeStart: new("2099-01-02"), RangeEnd: new("2099-01-02"), CampaignID: new("c")}, []string{"a", "b", "c"}},
		{"week", dto.EventsFilterRequest{View: new("week"), RangeStart: new("2099-01-02"), RangeEnd: new("2099-01-02T10:00")}, []string{"a"}},
		{"empty", dto.EventsFilterRequest{View: new("month"), RangeStart: new("2099-01-05"), RangeEnd: new("2099-01-01"), CampaignID: new("other")}, nil},
		{"open", dto.EventsFilterRequest{View: new("week")}, []string{"e", "a", "b", "c", "d"}},
		{"past", dto.EventsFilterRequest{SecondaryFilter: new("past")}, []string{"h", "g", "f"}},
		{"distance", dto.EventsFilterRequest{View: new("distance")}, []string{"d", "c", "e", "b", "a"}},
		{"near", dto.EventsFilterRequest{Sort: new("distance"), Limit: new(int32(2))}, []string{"d", "c"}},
		{"boost", dto.EventsFilterRequest{SecondaryFilter: new("relevant")}, []string{"e", "a", "b", "c", "d"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.q.Filter = new("my-events")
			db := testdb.Offline(t, rows, eventRows())
			page, err := reads.Filter(ctx, db.DB, user, tc.q)
			if err != nil {
				t.Fatal(err)
			}
			for _, key := range []string{"items", "records"} {
				var ids []string
				for _, e := range page[key].([]dto.Event) {
					ids = append(ids, listParam(e.ID))
					if listParam(e.ID) == "a" && listParam(e.PendingReason) != "payment" {
						t.Fatal(e.PendingReason)
					}
				}
				if !slices.Equal(ids, tc.want) {
					t.Error(key, ids)
				}
			}
		})
	}
	invalid := row("a", "2099-01-01", 0, 0)
	invalid["pricing"] = "invalid"
	for _, steps := range [][]bson.D{{testdb.Failure()}, {rows, testdb.Failure()}, {eventRows(invalid), eventRows(a)}} {
		db := testdb.Offline(t, steps...)
		if _, err := reads.Filter(ctx, db.DB, user, dto.EventsFilterRequest{Filter: new("my-events")}); err == nil || len(db.Commands) != len(steps) {
			t.Fatal(err, len(db.Commands))
		}
	}
}

func TestRelevantTieUsesLatestStart(t *testing.T) {
	rows := eventRows(bson.M{"sourceId": "first", "ownerUserId": "u", "creatorUserId": "u", "startAtIso": "2099-01-01T10:00"}, bson.M{"sourceId": "last", "ownerUserId": "u", "creatorUserId": "u", "startAtIso": "2099-01-01T11:00"})
	db := testdb.Offline(t, rows, rows, eventRows())
	page, err := eventListReads("").Filter(t.Context(), db.DB, bson.M{"userId": "u"}, dto.EventsFilterRequest{Filter: new("my-events"), SecondaryFilter: new("relevant")})
	if err != nil || page["total"] != 2 || listParam(page["records"].([]dto.Event)[0].ID) != "last" {
		t.Fatal(err, page)
	}
}
