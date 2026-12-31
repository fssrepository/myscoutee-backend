package service

import (
	"context"
	"encoding/json"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	changes "github.com/fssrepository/myscoutee-base/server/go/common/config/mongo"
	base "github.com/fssrepository/myscoutee-base/server/go/domain/integrations/service"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func changeID(t *testing.T) bson.RawValue {
	t.Helper()
	typ, data, err := bson.MarshalValue("doc")
	if err != nil {
		t.Fatal(err)
	}
	return bson.RawValue{Type: typ, Value: data}
}

func TestWatchResourceChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		WatchResourceChanges(ctx, &changes.Changes{}, nil)
		empty := testdb.Rows(webhookSubscriptions)
		subscribed := testdb.Rows(mcpSubscriptions, bson.M{"ownerUserId": "owner", "name": base.EventChanged})
		db := testdb.Offline(t, testdb.Failure(), empty, empty, empty, subscribed, testdb.Rows("events"), testdb.Failure())
		queue := make(chan changes.DocumentChange)
		go runResourceChanges(ctx, db.DB, queue)
		for _, entry := range []changes.DocumentChange{
			{Collection: "events", Operation: "delete"},
			{Collection: "events", Operation: "insert"},
			{Collection: "assets", Operation: "replace"},
			{Collection: "events", Operation: "update"},
			{Collection: mcpSubscriptions, Operation: "insert"},
			{Collection: "events", Operation: "update"},
			{Collection: "events", Operation: "update"},
		} {
			entry.ID = changeID(t)
			queue <- entry
		}
		synctest.Wait()
		if len(db.Commands) != 7 || db.Commands[5].Lookup("find").StringValue() != "events" {
			t.Fatal(db.Commands)
		}
		cancel()
		synctest.Wait()
	})
}

func TestCancelDuringPublish(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	db := testdb.Offline(t)
	db.Respond = func(_ string, cmd bson.M) bson.D {
		switch cmd["find"] {
		case webhookSubscriptions:
			return testdb.Rows(webhookSubscriptions, bson.M{"ownerUserId": "owner", "eventTypes": []string{base.EventChanged}})
		case mcpSubscriptions:
			return testdb.Rows(mcpSubscriptions)
		default:
			cancel()
			return testdb.Failure()
		}
	}
	queue := make(chan changes.DocumentChange, 1)
	queue <- changes.DocumentChange{ID: changeID(t), Collection: "events", Operation: "replace"}
	runResourceChanges(ctx, db.DB, queue)
	if len(db.Commands) != 3 {
		t.Fatal(db.Commands)
	}
}

func TestChangeTargets(t *testing.T) {
	for _, replies := range [][]bson.D{{testdb.Rows(webhookSubscriptions, bson.M{"eventTypes": 1})}, {testdb.Rows(webhookSubscriptions), testdb.Failure()}} {
		if _, err := loadTargets(t.Context(), testdb.Offline(t, replies...).DB); err == nil {
			t.Fatal("lookup succeeded")
		}
	}
	db := testdb.Offline(t, testdb.Rows(webhookSubscriptions, bson.M{"eventTypes": []string{"unknown", base.EventChanged, base.AssetChanged}, "ownerUserId": "owner"}), testdb.Rows(mcpSubscriptions, bson.M{"name": base.AssetChanged, "ownerUserId": "second"}, bson.M{"name": base.EventChanged}))
	got, err := loadTargets(t.Context(), db.DB)
	if err != nil || len(got) != 2 || len(got[base.EventChanged]) != 1 || !got[base.AssetChanged]["second"] || !got[base.AssetChanged]["owner"] {
		t.Fatal(got, err)
	}
}

func TestParticipantChange(t *testing.T) {
	for _, member := range []bson.M{{}, {"userId": "gone"}} {
		change, err := participantChange(t.Context(), testdb.Offline(t, testdb.Rows("users")).DB, member)
		if err != nil || change["kind"] != "participant" || change["participant"] != nil {
			t.Fatal(change, err)
		}
	}
	for _, images := range []any{nil, bson.A{}, bson.A{1}, bson.A{"first", "second"}} {
		db := testdb.Offline(t, testdb.Rows("users", bson.M{"images": images, "name": "User", "email": "private"}))
		change, err := participantChange(t.Context(), db.DB, bson.M{"userId": "u", "role": "admin"})
		if err != nil {
			t.Fatal(err)
		}
		p := change["participant"].(bson.M)
		a, _ := images.(bson.A)
		if p["email"] != nil || p["name"] != "User" || (p["profileImage"] == "first") != (len(a) == 2) || change["role"] != "admin" {
			t.Fatal(change)
		}
	}
}

func TestPublishResourceFilters(t *testing.T) {
	targets := changeTargets{base.EventChanged: {"owner": true}}
	fail, none := testdb.Failure(), testdb.Rows(mcpSubscriptions)
	subs := testdb.Rows(webhookSubscriptions)
	has := testdb.Rows(mcpSubscriptions, bson.M{"n": 1})
	event := bson.M{"ownerUserId": "owner", "sourceId": "e", "creatorUserId": "owner"}
	for _, tc := range []struct {
		coll    string
		saved   bson.M
		replies []bson.D
		failed  bool
	}{
		{"other", nil, nil, false},
		{"assets", nil, nil, false},
		{"activityMembers", nil, []bson.D{none}, false},
		{"activityMembers", nil, []bson.D{fail}, true},
		{"activityMembers", bson.M{}, nil, false},
		{"activityMembers", bson.M{"ownerId": "id"}, nil, false},
		{"activityMembers", bson.M{"ownerId": "id", "ownerType": "asset"}, nil, false},
		{"events", bson.M{"ownerUserId": "owner"}, nil, false},
		{"events", bson.M{"ownerUserId": "owner", "admins": bson.A{"owner"}, "_id": "e"}, []bson.D{fail}, true},
		{"events", nil, []bson.D{fail}, true},
		{"events", event, []bson.D{subs, fail}, true},
		{"events", event, []bson.D{subs, none}, false},
		{"events", event, []bson.D{subs, has, fail}, true},
		{"events", event, []bson.D{subs, has, none, fail}, true},
		{"activityMembers", nil, []bson.D{testdb.Rows("activityMembers", bson.M{"ownerId": "e", "ownerType": "event", "userId": "u"}), testdb.Rows("events", event), subs, has, none, fail}, true},
	} {
		db := testdb.Offline(t, tc.replies...)
		err := targets.publish(t.Context(), db.DB, changes.DocumentChange{ID: changeID(t), Collection: tc.coll, Snapshot: tc.saved})
		if (err != nil) != tc.failed || len(db.Commands) != len(tc.replies) {
			t.Fatal(tc.coll, tc.saved, err, len(db.Commands), len(tc.replies))
		}
	}
}

func TestPublishResourceDeliveries(t *testing.T) {
	targets := changeTargets{base.EventChanged: {"owner": true, "other": true}, base.AssetChanged: {"owner": true}}
	subs := testdb.Rows(webhookSubscriptions, bson.M{"_id": "sub", "tokenId": "token"})
	none := testdb.Rows(mcpSubscriptions)
	replies := []bson.D{subs, watchToken(), watchOwner(), testdb.Rows(externalIDs), none, testdb.Written(1)}
	db := testdb.Offline(t, replies...)
	if err := targets.publish(t.Context(), db.DB, changes.DocumentChange{Collection: "assets", Snapshot: bson.M{"ownerUserId": "owner", "assetId": "asset", "quantity": 3}}); err != nil {
		t.Fatal(err)
	}
	resource := func(raw bson.Raw) bson.M {
		var payload struct{ Resource bson.M }
		if err := json.Unmarshal([]byte(raw.Lookup("documents", "0", "payloadJson").StringValue()), &payload); err != nil {
			t.Fatal(err)
		}
		return payload.Resource
	}
	if asset := resource(db.Commands[5]); asset["quantity"] != float64(3) || asset["capacityTotal"] != float64(0) || asset["externalId"] != "asset" {
		t.Fatal(asset)
	}
	event := bson.M{"ownerUserId": "owner", "sourceId": "e", "acceptedMembers": 2}
	rows := testdb.Rows("events", bson.M{}, bson.M{"sourceId": "e"}, event, event, bson.M{"ownerUserId": "other", "sourceId": "e"})
	steps := append([]bson.D{rows}, replies[:4]...)
	steps = append(steps, testdb.Rows("users", bson.M{"name": "User"}), none, testdb.Written(1), none, testdb.Rows(mcpSubscriptions, bson.M{"n": 1}), none, none)
	db = testdb.Offline(t, steps...)
	typ, data, err := bson.MarshalValue(bson.NewObjectID())
	if err != nil {
		t.Fatal(err)
	}
	member := bson.M{"ownerType": "event", "ownerId": "e", "userId": "u", "role": "guest"}
	err = targets.publish(t.Context(), db.DB, changes.DocumentChange{Collection: "activityMembers", ID: bson.RawValue{Type: typ, Value: data}, Snapshot: member})
	if err != nil || len(db.Commands) != len(steps) {
		t.Fatal(err, len(db.Commands))
	}
	got := resource(db.Commands[7])
	if got["acceptedParticipants"] != float64(2) || got["change"].(map[string]any)["role"] != "guest" || db.Commands[0].Lookup("filter", "sourceId").StringValue() != "e" {
		t.Fatal(got)
	}
}
