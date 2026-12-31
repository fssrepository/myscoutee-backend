package service

import (
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestRefreshEventCountersBatchesProfilesAndWatchesByAccount(t *testing.T) {
	profile := bson.M{"userId": "profile", "accountUserId": "account"}
	watch := bson.M{"userId": "account", "eventId": "e"}
	db := testdb.Offline(t, testdb.Rows("users", profile), testdb.Rows("users", profile, bson.M{"userId": "other", "accountUserId": "account"}),
		testdb.Rows("eventWatchSubscriptions", watch, watch, bson.M{"userId": "profile", "eventId": ""}),
		testdb.Rows("events"), testdb.Rows("activityMembers"), testdb.Rows("eventTickets"), testdb.Written(1),
		testdb.Rows("events"), testdb.Rows("activityMembers"), testdb.Rows("eventTickets"), testdb.Written(1))
	if err := RefreshEventCounters(t.Context(), db.DB, []string{"profile", "profile"}); err != nil || len(db.Commands) != 11 {
		t.Fatal(err, db.Commands)
	}
	for i, user := range []string{"profile", "account"} {
		tickets, update := db.Commands[5+i*4], db.Commands[6+i*4]
		ids, _ := tickets.Lookup("filter", "holderUserId", "$in").Array().Values()
		if len(ids) != 1+i*2 || ids[0].StringValue() != user {
			t.Fatal(tickets)
		}
		if update.Lookup("updates", "0", "q", "userId").StringValue() != user || update.Lookup("updates", "0", "u", "$set", "activities.event.watchlist").AsInt64() != int64(i) {
			t.Fatal(update)
		}
	}
}

func TestEventBucketPriorities(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	rows := []bson.M{
		{}, {"sourceId": "expired", "endAtIso": "2026-01-01T00:00:00Z"},
		{"sourceId": "host", "ownerUserId": "u", "creatorUserId": "u", "startAtIso": "2026-01-02T00:00:00Z"},
		{"sourceId": "review", "status": "UR", "admins": bson.A{"u"}},
		{"sourceId": "blocked", "status": "B"},
		{"sourceId": "invited", "invitedMemberUserIds": bson.A{"u"}},
		{"sourceId": "pending", "pendingRequestMemberUserIds": bson.A{"u"}},
		{"sourceId": "accepted", "status": "DR", "acceptedMemberUserIds": bson.A{"u"}},
		{"sourceId": "unrelated", "status": "DR"},
		{"sourceId": "deleted"},
		{"sourceId": "trash", "status": "T", "creatorUserId": "u", "ownerUserId": "u"},
		{"sourceId": "removed", "status": "T"},
		{"sourceId": "suppressed", "ownerUserId": "x", "creatorUserId": "x"},
		{"sourceId": "suppressed", "ownerUserId": "u", "status": "T", "statusBeforeSuppression": "A"},
		{"sourceId": "suppressed", "ownerUserId": "y"},
		{"sourceId": "no-overlay", "ownerUserId": "x", "creatorUserId": "x"},
		{"sourceId": "no-source", "ownerUserId": "x"},
	}
	deleted := map[string]bool{"deleted": true}
	suppressed := map[string]bool{"suppressed": true, "no-overlay": true, "no-source": true}
	got := eventBucketCounts("u", rows, deleted, suppressed, now)
	want := map[string]int{"all": 8, "active": 3, "hosting": 2, "pending": 3, "drafts": 1, "invitations": 1, "trash": 3, "watchlist": 0}
	if !maps.Equal(got, want) {
		t.Fatal(got)
	}
}

func TestEventCounterRefresh(t *testing.T) {
	if err := RefreshEventCounters(t.Context(), nil, nil); err != nil {
		t.Fatal(err)
	}
	empty := accountRows()
	user := accountRows(bson.M{"userId": "u"})
	direct := accountRows(bson.M{"sourceId": "child", "parentEventId": "parent"})
	members := accountRows(bson.M{"ownerId": "d", "status": "deleted"}, bson.M{"ownerId": "s", "status": "suppressed", "suppressionRootOwnerId": "s", "statusBeforeSuppression": "A"}, bson.M{"ownerId": "skip", "status": "suppressed"}, bson.M{"ownerId": "other", "status": "suppressed", "suppressionRootOwnerId": "other"}, bson.M{"ownerId": "accepted", "status": "accepted"})
	events := accountRows(bson.M{"sourceId": "parent"}, bson.M{"sourceId": "d"})
	steps := []bson.D{user, empty, empty, direct, members, events, empty, testdb.Written(1)}
	for i := range steps {
		trial := append(slices.Clone(steps[:i]), testdb.Failure())
		if err := RefreshEventCounters(t.Context(), testdb.Offline(t, trial...).DB, []string{"u"}); err == nil {
			t.Fatal(i)
		}
	}
	db := testdb.Offline(t, steps...)
	if err := RefreshEventCounters(t.Context(), db.DB, []string{"u"}); err != nil {
		t.Fatal(err)
	}
	var ids []string
	if err := db.Commands[5].Lookup("filter", "sourceId", "$in").Unmarshal(&ids); err != nil || !slices.Equal(ids, []string{"parent", "d", "s"}) {
		t.Fatal(ids, err)
	}
	update := db.Commands[7].Lookup("updates", "0", "u", "$set").Document()
	if update.Lookup("activities.event.trash").Int32() != 1 || update.Lookup("activities.events").Int32() != 1 {
		t.Fatal(update)
	}
	for i, reply := range []bson.D{empty, accountRows(bson.M{"activities": bson.M{"event": bson.M{"active": 1}}})} {
		if got, err := StoredEventCounters(t.Context(), testdb.Offline(t, reply).DB, "u"); err != nil || got["active"] != i {
			t.Fatal(got, err)
		}
	}
}

func TestEventSourceRefresh(t *testing.T) {
	source := accountRows(bson.M{"ownerUserId": "host", "creatorUserId": "host", "admins": bson.A{"admin"}})
	members := accountRows(bson.M{"userId": "user"})
	empty := accountRows()
	steps := []bson.D{source, members, empty, empty, empty, testdb.Written(1), empty}
	for i := range steps {
		trial := append(slices.Clone(steps[:i]), testdb.Failure())
		if err := RefreshEventSourceCounters(t.Context(), testdb.Offline(t, trial...).DB, "e"); err == nil {
			t.Fatal(i)
		}
	}
	db := testdb.Offline(t, steps...)
	if err := RefreshEventSourceCounters(t.Context(), db.DB, "e"); err != nil || len(db.Commands) != len(steps) {
		t.Fatal(err, db.Commands)
	}
	if db.Commands[2].Lookup("filter", "userId", "$in", "2").StringValue() != "user" || db.Commands[6].Lookup("filter", "following.organizerIds", "$in", "0").StringValue() != "host" {
		t.Fatal(db.Commands)
	}
}

func TestAssetCounterRefresh(t *testing.T) {
	if err := RefreshAssetCounters(t.Context(), nil, ""); err != nil {
		t.Fatal(err)
	}
	rows := testdb.Rows("assets", bson.M{"type": "Supplies", "status": "T"}, bson.M{"type": "other"}, bson.M{"type": "Accommodation"}, bson.M{"type": "Supplies"}, bson.M{"type": "Transport", "requests": bson.A{bson.M{"status": "accepted"}, bson.M{"status": "Pending", "requestKind": "Manual"}, bson.M{"status": "pending"}}})
	if err := RefreshAssetCounters(t.Context(), brokenAccountRow(t, rows), "u"); err == nil {
		t.Fatal("decode failure")
	}
	for _, steps := range [][]bson.D{{testdb.Failure()}, {pendingCursor("assets"), testdb.Failure(), testdb.Written(1)}, {rows, testdb.Failure()}} {
		if err := RefreshAssetCounters(t.Context(), testdb.Offline(t, steps...).DB, "u"); err == nil {
			t.Fatal(steps)
		}
	}
	db := testdb.Offline(t, rows, testdb.Written(1))
	if err := RefreshAssetCounters(t.Context(), db.DB, "u"); err != nil {
		t.Fatal(err)
	}
	update := db.Commands[1].Lookup("updates", "0", "u", "$set").Document()
	for _, key := range []string{"cars", "accommodation", "supplies", "asset.carsPending"} {
		if update.Lookup("activities."+key).Int32() != 1 {
			t.Fatal(update)
		}
	}
}
