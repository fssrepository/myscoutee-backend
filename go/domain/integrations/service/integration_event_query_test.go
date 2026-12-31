package service

import (
	"context"
	"encoding/json"
	"strconv"
	"testing"
	"time"

	events "github.com/fssrepository/myscoutee-backend/go/domain/events/service"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	changes "github.com/fssrepository/myscoutee-base/server/go/common/config/mongo"
	base "github.com/fssrepository/myscoutee-base/server/go/domain/integrations/service"
	jobs "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/service"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func TestEventOwnership(t *testing.T) {
	if ok, err := EventOwnership(t.Context(), nil, "owner", "unknown", "id"); ok || err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{base.EventChanged, base.AssetChanged, base.EventEncounters} {
		db := testdb.Offline(t, testdb.Rows("data"), testdb.Rows("data", bson.M{"_id": "id"}), testdb.Failure())
		for i := range 3 {
			ok, err := EventOwnership(t.Context(), db.DB, "owner", name, "id")
			if ok != (i == 1) || (err != nil) != (i == 2) {
				t.Fatal(i, ok, err)
			}
		}
		filter := db.Commands[0].Lookup("filter").Document()
		if filter.Lookup("ownerUserId").StringValue() != "owner" || name == base.AssetChanged && filter.Lookup("assetId").StringValue() != "id" || name != base.AssetChanged && filter.Lookup("$or", "1", "admins").StringValue() != "owner" {
			t.Fatal(filter)
		}
	}
}

func TestEventMapping(t *testing.T) {
	for _, mode := range []string{"Tournament", "Casual", "Mingle"} {
		event := bson.M{"title": "Test", "status": "DR", "mode": mode, "mingleConfiguration": bson.M{"groupSize": 5, "secret": "omit"}}
		mapped := testdb.Rows(externalIDs, bson.M{"externalId": "app"})
		db := testdb.Offline(t, testdb.Rows("events", event), mapped)
		got, code := Event(t.Context(), db.DB, "owner", "e")
		if code != 200 || got["mode"] != mode || got["status"] != "DR" || *got["id"].(*string) != "app" || got["mingleConfiguration"].(bson.M)["secret"] != nil {
			t.Fatal(got, code)
		}
	}
	if row, err := mappedResource(t.Context(), testdb.Offline(t, testdb.Rows(externalIDs)).DB, "owner", "asset", "asset", nil); err != nil || row["externalId"] != "asset" {
		t.Fatal(err, row)
	}
}

func mingleReplies(ids ...string) []bson.D {
	return []bson.D{
		testdb.Rows("events", bson.M{"mode": "Mingle"}),
		testdb.Rows(externalIDs),
		testdb.Rows("activityMingleSessions", bson.M{"revision": 7}),
		testdb.Rows("activityMingleRounds", bson.M{"tables": bson.A{bson.M{"memberUserIds": ids}}}),
		testdb.Rows(externalIDs, bson.M{"internalId": "a", "externalId": "mapped"}),
	}
}

func TestEncounterPages(t *testing.T) {
	for _, q := range [][2]int{{-1, 2}, {0, 0}, {0, 1001}} {
		if _, code := Encounters(t.Context(), nil, "owner", "e", q[0], q[1]); code != 400 {
			t.Fatal(q, code)
		}
	}
	for i := range mingleReplies() {
		steps := mingleReplies("a", "b")
		steps[i] = testdb.Failure()
		if _, code := Encounters(t.Context(), testdb.Offline(t, steps...).DB, "owner", "e", 0, 10); code != 503 {
			t.Fatal(i, code)
		}
	}
	for _, steps := range [][]bson.D{{testdb.Rows("events", bson.M{}), testdb.Rows(externalIDs)}, {mingleReplies()[0], testdb.Rows(externalIDs), testdb.Rows("activityMingleSessions")}} {
		if _, code := Encounters(t.Context(), testdb.Offline(t, steps...).DB, "owner", "e", 0, 10); code != 409 {
			t.Fatal(code)
		}
	}
	for _, offset := range []int{0, 2, 5} {
		db := testdb.Offline(t, mingleReplies("b", "a", "", "b", "c", " ")...)
		page, code := Encounters(t.Context(), db.DB, "owner", "e", offset, 2)
		if code != 200 || page["total"] != 3 || len(page["pairs"].([]bson.M)) != min(2, max(0, 3-offset)) || (page["nextOffset"] == 2) != (offset == 0) {
			t.Fatal(page, code)
		}
		if offset == 0 {
			pair := page["pairs"].([]bson.M)[0]
			if pair["first"].(bson.M)["id"] != "mapped" || pair["second"].(bson.M)["id"] != nil {
				t.Fatal(pair)
			}
		}
	}
}

func TestEnqueueEncounters(t *testing.T) {
	fail, empty := testdb.Failure(), testdb.Rows(webhookSubscriptions)
	subscribed := testdb.Rows("mcpEventSubscriptions", bson.M{"n": 1})
	none := testdb.Rows("mcpEventSubscriptions")
	for _, steps := range [][]bson.D{{fail}, {empty, fail}, {empty, subscribed, testdb.Rows("events")}, append(append([]bson.D{empty, subscribed}, mingleReplies()[:4]...), fail)} {
		db := testdb.Offline(t, steps...)
		if err := enqueueEncounters(t.Context(), db.DB, "owner", "e"); err == nil || len(db.Commands) != len(steps) {
			t.Fatal(err, len(db.Commands))
		}
	}
	ids := make([]string, 46)
	for i := range ids {
		ids[i] = strconv.Itoa(i)
	}
	subs := testdb.Rows(webhookSubscriptions, bson.M{"_id": "sub", "tokenId": "token"})
	steps := append([]bson.D{subs, watchToken(), watchOwner()}, mingleReplies(ids...)...)
	steps = append(steps, none, testdb.Written(1), testdb.Written(1))
	db := testdb.Offline(t, steps...)
	if err := enqueueEncounters(t.Context(), db.DB, "owner", "e"); err != nil || len(db.Commands) != len(steps) {
		t.Fatal(err, len(db.Commands))
	}
	for i, want := range []int{1000, 35} {
		var body struct {
			Resource struct {
				Offset     int
				Pairs      []json.RawMessage
				NextOffset *int
			}
		}
		payload := db.Commands[9+i].Lookup("documents", "0", "payloadJson").StringValue()
		if err := json.Unmarshal([]byte(payload), &body); err != nil || len(body.Resource.Pairs) != want || body.Resource.Offset != i*1000 || (body.Resource.NextOffset != nil) != (i == 0) {
			t.Fatal(i, err, len(body.Resource.Pairs))
		}
	}
}

func TestEncounterPublication(t *testing.T) {
	t.Setenv("ADMIN_STATS_ENABLED", "false")
	WatchEncounters(&changes.Changes{}, nil, jobs.Routing{})
	routing := jobs.Routing{Workspaces: func(context.Context, *mongo.Database, []string) (map[string]jobs.Workspace, error) { return nil, nil }}
	fail, w := testdb.Failure(), testdb.Written(1)
	pending := testdb.Rows("activityMingleSessions", bson.M{"eventId": "e", "revision": 2})
	empty := testdb.Rows("activityMingleSessions")
	cfg := bson.M{"ruleKey": "integration-encounters", "enabled": true, "triggerKind": "timed", "timing": bson.M{"mode": "interval", "time": "00:00", "timezone": "UTC", "intervalAmount": 1, "intervalUnit": "minutes"}}
	rule, saved := testdb.Rows("notificationRuleConfigs", cfg), bson.D{{Key: "ok", Value: 1}, {Key: "value", Value: cfg}}
	for _, tc := range []struct {
		steps         []bson.D
		failed, retry bool
	}{
		{[]bson.D{fail}, true, false},
		{[]bson.D{empty}, false, false},
		{[]bson.D{pending, fail}, true, false},
		{[]bson.D{pending, rule, fail, empty}, true, false},
		{[]bson.D{pending, rule, empty, pending}, false, true},
		{[]bson.D{pending, rule, pending, rule, saved, fail, saved, empty}, true, false},
		{[]bson.D{pending, rule, pending, rule, saved, testdb.Rows("events"), fail, saved, pending}, false, true},
		{[]bson.D{pending, rule, pending, rule, saved, testdb.Rows("events"), w, saved, empty}, false, false},
	} {
		db := testdb.Offline(t, tc.steps...)
		start := time.Now()
		due, err := encounterSubscription(&jobs.NotificationRuleRegistry{DB: db.DB}, routing).Run(t.Context())
		if (err != nil) != tc.failed || len(db.Commands) != len(tc.steps) || due.IsZero() == tc.retry || tc.retry && due.Before(start.Add(5*time.Second)) {
			t.Fatal(err, len(db.Commands), len(tc.steps), due)
		}
	}
	for _, failed := range []bool{false, true} {
		steps := []bson.D{testdb.Rows(webhookSubscriptions), testdb.Rows("mcpEventSubscriptions"), w}
		if failed {
			steps = []bson.D{fail}
		}
		db := testdb.Offline(t, steps...)
		err := publishEncounters(t.Context(), db.DB, events.MinglePublication{Owner: "owner", EventID: "e"})
		if (err != nil) != failed || len(steps) != len(db.Commands) {
			t.Fatal(err, len(db.Commands))
		}
	}
}
