package service

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	groups "github.com/fssrepository/myscoutee-backend/go/domain/groups/api"
	changes "github.com/fssrepository/myscoutee-base/server/go/common/config/mongo"
	jobs "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/service"
)

type eventStream struct{ changes.Subscription }

func (s *eventStream) Watch(sub changes.Subscription) { s.Subscription = sub }
func eventRouting(fail bool) jobs.Routing {
	return jobs.Routing{Workspaces: func(context.Context, *mongo.Database, []string) (map[string]jobs.Workspace, error) {
		if fail {
			return nil, errors.New("route")
		}
		return map[string]jobs.Workspace{"space": {BaseID: groups.BaseIDs[1]}}, nil
	}}
}
func eventRule(key string) (bson.D, bson.D) {
	cfg := bson.M{"ruleKey": key, "baseGroupId": groups.BaseIDs[1], "enabled": true, "triggerKind": "timed", "timing": bson.M{"mode": "interval", "time": "00:00", "timezone": "UTC", "intervalAmount": 1, "intervalUnit": "minutes"}}
	if key == RandomRule || key == MetRule {
		delete(cfg, "baseGroupId")
	}
	return eventRows(cfg), eventValue(cfg)
}

func TestWatchEvent(t *testing.T) {
	ctx := t.Context()
	ok, fail, none := testdb.Written(1), testdb.Failure(), eventRows()
	db := testdb.Offline(t, ok)
	if err := EnsureWatchIndexes(ctx, db.DB); err != nil || db.Commands[0].Lookup("indexes", "3", "name").StringValue() != "event_watch_sync_key" {
		t.Fatal(err)
	}
	user := bson.M{"userId": "u"}
	active := eventRows(bson.M{"sourceId": "e", "capacityTotal": 2})
	friends := eventRows(bson.M{"sourceId": "e", "creatorUserId": "c", "visibility": "Friends only"})
	for _, tc := range []struct {
		name             string
		user             bson.M
		id               string
		watch            bool
		replies          []bson.D
		status           int
		watched, changed bool
	}{
		{"anonymous", nil, "e", true, nil, 401, false, false},
		{"blank", user, " ", true, nil, 400, false, false},
		{"lookup", user, "e", true, []bson.D{fail}, 503, false, false},
		{"absent", user, "e", true, []bson.D{none}, 404, false, false},
		{"creator inactive", user, "e", true, []bson.D{eventRows(bson.M{}, bson.M{"sourceId": "e", "generated": true}, bson.M{"sourceId": "e", "parentEventId": "p"}, bson.M{"sourceId": "e", "creatorUserId": "c", "ownerUserId": "u"}, bson.M{"sourceId": "e", "creatorUserId": "c", "ownerUserId": "c", "status": "D"}, bson.M{"sourceId": "e", "creatorUserId": "c", "ownerUserId": "a"})}, 404, false, false},
		{"workspace", user, "e", true, []bson.D{eventRows(bson.M{"sourceId": "e", "workspaceGroupId": "other"})}, 404, false, false},
		{"friend lookup", user, "e", true, []bson.D{friends, fail}, 503, false, false},
		{"private", user, "e", true, []bson.D{friends, none}, 404, false, false},
		{"upsert error", user, "e", true, []bson.D{active, fail}, 503, false, false},
		{"repeat", user, "e", true, []bson.D{active, ok}, 200, true, false},
		{"new", user, " e ", true, []bson.D{active, append(testdb.Written(1), bson.E{Key: "upserted", Value: bson.A{bson.M{"index": 0, "_id": "s"}}})}, 200, true, true},
		{"accepted", user, "e", true, []bson.D{eventRows(bson.M{"sourceId": "e", "acceptedMemberUserIds": bson.A{"u"}}), ok}, 200, false, true},
		{"creator", user, "e", true, []bson.D{eventRows(bson.M{"sourceId": "e", "creatorUserId": "u"}), ok}, 200, false, true},
		{"owner", user, "e", true, []bson.D{eventRows(bson.M{"sourceId": "e", "ownerUserId": "u"}), ok}, 200, false, true},
		{"unwatch", user, "e", false, []bson.D{testdb.Written(0)}, 200, false, false},
		{"delete error", user, "e", false, []bson.D{fail}, 503, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.replies...)
			result, status := WatchEvent(ctx, db.DB, tc.user, tc.id, tc.watch)
			if status != tc.status || len(db.Commands) != len(tc.replies) || status == 200 && (result["watched"] != tc.watched || result["changed"] != tc.changed || result["sourceId"] != "e") {
				t.Fatal(status, result, db.Commands)
			}
			if tc.watched && db.Commands[1].Lookup("updates", "0", "u", "$setOnInsert", "lastObservedAvailableCapacity").AsInt64() != 2 {
				t.Fatal(db.Commands)
			}
		})
	}
}

func TestWatchAudienceAndSlots(t *testing.T) {
	ctx := t.Context()
	for _, tc := range []struct {
		event  bson.M
		full   bool
		places int
	}{
		{bson.M{"full": true}, true, 0}, {nil, false, 0}, {bson.M{"capacityTotal": 2, "acceptedMembers": 3}, true, 0},
		{bson.M{"slotsEnabled": true, "generated": true, "capacityTotal": 2}, false, 2},
		{bson.M{"slotsEnabled": true, "upcomingSlots": bson.A{bson.M{"capacityTotal": 1, "acceptedMembers": 2}, bson.M{"capacityTotal": 5, "acceptedMembers": 2}}}, false, 3},
	} {
		if full, n := watchAvailability(tc.event); full != tc.full || n != tc.places {
			t.Fatal(tc, full, n)
		}
	}
	for _, event := range []bson.M{nil, {"sourceId": "e", "generated": true}, {"sourceId": "e", "eventType": "Tournament-room"}, {"sourceId": "e", "status": "D"}} {
		if a, err := WatchlistAudience(ctx, nil, event, nil, ""); err != nil || len(a) != 0 {
			t.Fatal(a, err)
		}
	}
	if ok, _ := watchVisible(ctx, nil, nil, ""); ok {
		t.Fatal("anonymous")
	}
	if ok, _ := watchVisible(ctx, nil, bson.M{"status": "D"}, "u"); ok {
		t.Fatal("deleted")
	}
	watchers := eventRows(bson.M{}, bson.M{"userId": "actor"}, bson.M{"userId": "invited"}, bson.M{"userId": "w"}, bson.M{"userId": "w"})
	for _, tc := range []struct {
		visibility string
		steps      []bson.D
		fail       bool
		want       []string
	}{
		{"", []bson.D{testdb.Failure()}, true, nil},
		{"Friends only", []bson.D{watchers, testdb.Failure()}, true, nil},
		{"Invitation only", []bson.D{watchers}, false, nil},
		{"Friends only", []bson.D{watchers, eventRows(bson.M{})}, false, []string{"w"}},
	} {
		db := testdb.Offline(t, tc.steps...)
		a, err := WatchlistAudience(ctx, db.DB, bson.M{"sourceId": "e", "creatorUserId": "c", "visibility": tc.visibility}, bson.M{"invitedMemberUserIds": []string{"invited"}}, "actor")
		if (err != nil) != tc.fail || !slices.Equal(a, tc.want) {
			t.Fatal(tc.visibility, a, err)
		}
	}
}

func TestEventWatchJob(t *testing.T) {
	t.Setenv("ADMIN_STATS_ENABLED", "false")
	rule, saved := eventRule(watchRule)
	empty, fail, found := eventRows(), testdb.Failure(), eventRows(bson.M{"_id": "s"})
	for _, tc := range []struct {
		name            string
		steps           []bson.D
		fail, scheduled bool
	}{
		{"idle", []bson.D{empty}, false, false},
		{"probe", []bson.D{fail}, true, false},
		{"rules", []bson.D{found, fail}, true, true},
		{"begin", []bson.D{found, rule, fail}, true, true},
		{"busy", []bson.D{found, rule, empty}, false, true},
		{"aggregate", []bson.D{found, rule, rule, saved, fail, saved}, true, true},
		{"complete", []bson.D{found, rule, rule, saved, empty, saved}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			stream := new(eventStream)
			WatchAvailability(stream, &jobs.NotificationRuleRegistry{DB: db.DB}, jobs.Outbox{DB: db.DB, Routing: eventRouting(false)}, nil)
			next, err := stream.Run(t.Context())
			if stream.Name != watchRule || next.IsZero() == tc.scheduled || (err != nil) != tc.fail || len(db.Commands) != len(tc.steps) {
				t.Fatal(next, err, len(db.Commands))
			}
		})
	}
}

func TestEventWatchCapacityChanges(t *testing.T) {
	ok, fail := testdb.Written(1), testdb.Failure()
	old := bson.M{"_id": "s", "eventId": "e", "userId": "u", "lastObservedFull": true}
	row := eventRows(old)
	available := eventRows(bson.M{"sourceId": "e", "capacityTotal": 2})
	member := eventRows(bson.M{"sourceId": "e", "creatorUserId": "u"})
	blocked := eventRows(bson.M{"userId": "u", "blockedUserIds": bson.A{watchRule}})
	for _, tc := range []struct {
		name  string
		steps []bson.D
		fail  bool
	}{
		{"route", nil, true}, {"aggregate", []bson.D{fail}, true}, {"cursor", []bson.D{row}, true},
		{"events", []bson.D{row, fail}, true},
		{"missing", []bson.D{row, eventRows()}, false},
		{"remove error", []bson.D{row, member, fail}, true},
		{"remove", []bson.D{eventRows(old, old), member, ok}, false},
		{"friend error", []bson.D{row, eventRows(bson.M{"sourceId": "e", "visibility": "Friends only", "creatorUserId": "c"}), fail}, true},
		{"private", []bson.D{row, eventRows(bson.M{"sourceId": "e", "visibility": "Invitation only"}), ok}, false},
		{"delivery error", []bson.D{row, available, fail}, true},
		{"opened", []bson.D{row, available, blocked, ok}, false},
		{"full", []bson.D{row, eventRows(bson.M{"sourceId": "e", "full": true}), ok}, false},
		{"initial", []bson.D{eventRows(bson.M{"eventId": "e"}), available, fail}, true},
		{"same", []bson.D{eventRows(bson.M{"eventId": "e", "lastObservedFull": false, "lastObservedAvailableCapacity": 2}), available}, false},
		{"different flag", []bson.D{eventRows(bson.M{"eventId": "e", "lastObservedFull": true, "lastObservedAvailableCapacity": 2}), available, ok}, false},
		{"increased", []bson.D{eventRows(bson.M{"eventId": "e", "userId": "u", "lastObservedAvailableCapacity": 1}), available, blocked, ok}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			var refreshed []string
			database := db.DB
			if tc.name == "cursor" {
				database = invalidEventDB(db, 0)
			}
			err := checkAvailability(t.Context(), database, nil, jobs.Outbox{DB: db.DB, Routing: eventRouting(tc.name == "route")}, func(_ context.Context, _ *mongo.Database, ids []string) error { refreshed = ids; return nil })
			if (err != nil) != tc.fail || len(db.Commands) != len(tc.steps) || slices.Equal(refreshed, []string{"u"}) != (tc.name == "remove") {
				t.Fatal(err, len(db.Commands), refreshed)
			}
			if tc.name == "increased" && db.Commands[3].Lookup("updates", "0", "u", "$set", "lastObservedAvailableCapacity").AsInt64() != 2 {
				t.Fatal(db.Commands)
			}
		})
	}
}
