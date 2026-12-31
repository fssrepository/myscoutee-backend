package service

import (
	"github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
	"slices"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestPersonalListSelection(t *testing.T) {
	l := newEventList(bson.M{"userId": "u"}, EventListReads{})
	l.Membership = map[string]string{"a": "accepted", "b": "pending", "c": "I", "m": "deleted", "x": "accepted", "t": "accepted"}
	l.tracked = map[string]bool{"a": true, "q": true}
	l.rows = []bson.M{
		{"sourceId": "x", "ownerUserId": "u", "creatorUserId": "u", "status": "A"},
		{"sourceId": "d", "admins": bson.A{"u"}, "status": "DR"},
		{"sourceId": "t", "ownerUserId": "u", "status": "T"},
		{"sourceId": "z", "ownerUserId": "u", "creatorUserId": "u", "status": "T"},
		{"sourceId": "a", "ownerUserId": "u"}, {"sourceId": "b", "ownerUserId": "u"},
		{"sourceId": "c"}, {"sourceId": "m", "ownerUserId": "u"}, {"sourceId": "q"},
		{"sourceId": "no", "ownerUserId": "u"}, {"sourceId": "slot", "generated": true},
	}
	check := func(rows []bson.M, want ...string) {
		t.Helper()
		ids := listIDs(rows)
		slices.Sort(ids)
		if !slices.Equal(ids, want) {
			t.Error(ids, want)
		}
	}
	check(l.userRows("attending"), "a", "b")
	check(l.userRows("items"), "a", "b", "c", "m", "q", "t", "x", "z")
	check(l.userRows("trash"), "m", "t", "z")
	l.rows = append(l.rows, l.rows[0])
	check(l.hosting(false), "d", "x")
	check(l.hosting(true), "d")
	db := testdb.Offline(t, eventRows(bson.M{"sourceId": "t", "invitedMemberUserIds": bson.A{"u"}}, bson.M{"sourceId": "c"}, bson.M{"sourceId": "a"}, bson.M{"sourceId": "i", "invitedMemberUserIds": bson.A{"u"}}))
	invited, err := l.invitations(t.Context(), db.DB)
	if err != nil {
		t.Fatal(err)
	}
	check(invited, "c", "i")
}

func TestListDependencies(t *testing.T) {
	ctx := t.Context()
	user := bson.M{"userId": "u"}
	none, fail := eventRows(), testdb.Failure()
	host := eventRows(bson.M{"sourceId": "e", "creatorUserId": "u", "ownerUserId": "u", "endAtIso": "2099-01-01T10:00:00Z"})
	member := eventRows(bson.M{"ownerId": "e", "userId": "u", "status": "pending", "requestKind": "approval"})
	watch := eventRows(bson.M{"eventId": "e"})
	for _, tc := range []struct {
		name, kind string
		limit      *int32
		cursor     string
		steps      []bson.D
		fail       bool
		total      int
	}{
		{"find", "my-events", nil, "", []bson.D{fail}, true, 0},
		{"roster", "my-events", nil, "", []bson.D{host, fail}, true, 0},
		{"manager", "my-events", nil, "", []bson.D{host, member, fail}, true, 0},
		{"invitations", "invitations", nil, "", []bson.D{none, fail}, true, 0},
		{"membership", "attending", nil, "", []bson.D{fail}, true, 0},
		{"children", "items", nil, "", []bson.D{none, member, fail}, true, 0},
		{"parent", "items", nil, "", []bson.D{none, member, eventRows(bson.M{"sourceId": "e", "parentEventId": "p"}), fail}, true, 0},
		{"watches", "items", new(int32(2)), "", []bson.D{none, none, fail}, true, 0},
		{"watched", "items", new(int32(2)), "", []bson.D{none, none, watch, fail}, true, 0},
		{"details", "my-events", new(int32(2)), "", []bson.D{host, fail}, true, 0},
		{"empty", "invitations", nil, "cursor", []bson.D{none, none}, false, 0},
		{"paged", "my-events", new(int32(2)), "", []bson.D{host, host, none}, false, 1},
		{"other", "items", new(int32(2)), "", []bson.D{none, none, none}, false, 0},
		{"mine", "my-events", nil, "", []bson.D{host, member, none}, false, 1},
		{"attending", "attending", nil, "", []bson.D{member, host, eventRows(bson.M{"sourceId": "e"}), eventRows(bson.M{"ownerId": "e", "role": "Member", "userId": "v"}, bson.M{"ownerId": "e", "userId": "u", "role": "Admin", "status": "accepted"})}, false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			result, err := eventListReads("").List(ctx, db.DB, user, tc.kind, tc.limit, tc.cursor)
			if (err != nil) != tc.fail || len(db.Commands) != len(tc.steps) {
				t.Fatal(err, len(db.Commands))
			}
			if err != nil {
				return
			}
			if tc.limit != nil || tc.cursor != "" {
				if page := result.(bson.M); page["total"] != tc.total || len(page["records"].([]dto.Event)) != tc.total {
					t.Fatal(page)
				}
			} else if rows := result.([]dto.Event); len(rows) != tc.total {
				t.Fatal(len(rows))
			}
		})
	}
	l := newEventList(user, EventListReads{})
	db := testdb.Offline(t, eventRows(bson.M{}, bson.M{"ownerId": "removed", "status": "removed"}, bson.M{"ownerId": "deleted", "status": "deleted"}))
	if err := l.loadMembership(ctx, db.DB, false); err != nil || len(l.Membership) != 0 {
		t.Fatal(l.Membership, err)
	}
}

func TestEventDetailsFallbacks(t *testing.T) {
	user := bson.M{"userId": "u"}
	page := []bson.M{{"_id": "1", "sourceId": "a", "ownerUserId": "u"}, {"sourceId": "b", "ownerUserId": "u"}, {"sourceId": "c", "title": "card"}}
	full := eventRows(bson.M{"_id": "1", "sourceId": "a", "creatorUserId": "host", "ownerUserId": "u", "title": "full"}, bson.M{"sourceId": "b", "ownerUserId": "v", "title": "source"})
	for _, tc := range []struct {
		name   string
		steps  []bson.D
		failed bool
	}{
		{"cards", []bson.D{full}, true}, {"users", []bson.D{full, testdb.Failure()}, true},
		{"ok", []bson.D{full, eventRows(bson.M{"userId": "host", "images": bson.A{"img"}}, bson.M{"userId": "u"})}, false},
	} {
		db := testdb.Offline(t, tc.steps...)
		l := newEventList(user, eventListReads(tc.name))
		rows, err := l.details(t.Context(), db.DB, page)
		if (err != nil) != tc.failed || len(db.Commands) != len(tc.steps) {
			t.Fatal(tc.name, err, len(db.Commands))
		}
		if !tc.failed && (len(rows) != 3 || rows[0].Title != "full" || rows[1].Title != "source" || rows[2].Title != "card") {
			t.Fatal(rows)
		}
	}
}
