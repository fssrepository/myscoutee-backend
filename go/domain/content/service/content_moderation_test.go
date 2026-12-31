package service

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func TestProjectModeration(t *testing.T) {
	for _, item := range []bson.M{nil, {"sourceId": "s"}, {"sourceId": "s", "status": "accepted"}} {
		if code := projectModeration(t.Context(), nil, item, nil); code != 503 {
			t.Fatal(code)
		}
	}
	for _, category := range []string{"asset", "event"} {
		item := bson.M{"category": category, "ownerUserId": "owner", "sourceId": "source", "status": "accepted"}
		if code := projectModeration(t.Context(), nil, item, nil); code != 503 {
			t.Fatal(category, code)
		}
		for i := range 3 {
			reply := testdb.Written(1)
			if i == 0 {
				reply = testdb.Failure()
			}
			called := false
			refresh := func(_ context.Context, _ *mongo.Database, id string) error {
				called = true
				if category == "asset" && id != "owner" || category == "event" && id != "source" {
					t.Fatal(category, id)
				}
				if i == 1 {
					return errors.New("refresh failed")
				}
				return nil
			}
			db := testdb.Offline(t, reply)
			code := projectModeration(t.Context(), db.DB, item, refresh)
			if (code == 200) != (i == 2) || called != (i > 0) {
				t.Fatal(i, category, code)
			}
		}
	}
}

func TestRegisterScopedContent(t *testing.T) {
	fail, w, empty := testdb.Failure(), testdb.Written(1), modRows()
	group := bson.M{"_id": "a", "ownerUserId": "u", "groupType": "work", "imageUrl": "image"}
	steps := []bson.D{empty, empty, w, w, w, empty, w, w}
	for i := range steps {
		trial := append(slices.Clone(steps[:i]), fail)
		db := testdb.Offline(t, trial...)
		if code := RegisterGroup(t.Context(), db.DB, group); code != 503 || len(db.Commands) != len(trial) {
			t.Fatal(i, code, db.Commands)
		}
	}
	for _, kind := range []string{"work", "community"} {
		db := testdb.Offline(t, steps...)
		group["groupType"] = kind
		if code := RegisterGroup(t.Context(), db.DB, group); code != 200 {
			t.Fatal(code, db.Commands)
		}
		if db.Commands[0].Lookup("filter", "_id").StringValue() != "group:myscoutee-"+kind || db.Commands[2].Lookup("updates", "0", "u", "$push", "pending", "item", "imageUrl").StringValue() != "image" {
			t.Fatal(db.Commands)
		}
	}
	if code := RegisterAsset(t.Context(), testdb.Offline(t, fail).DB, bson.M{"assetId": "a"}, nil); code != 503 {
		t.Fatal(code)
	}
	for _, reply := range []bson.D{fail, empty, modRows(bson.M{"workspaceGroupId": "g"})} {
		db := testdb.Offline(t, reply, fail)
		if code := RegisterEvent(t.Context(), db.DB, bson.M{"sourceId": "a"}, nil); code != 503 {
			t.Fatal(code)
		}
	}
}

func TestRegistrationQueue(t *testing.T) {
	empty, w := modRows(), testdb.Written(1)
	settings := func(delay any, cats ...string) bson.D {
		return modRows(bson.M{"settings": bson.M{"enabled": true, "autoApprove": true, "delayMinutes": delay, "categories": cats}})
	}
	for _, tc := range []struct {
		state  bson.D
		status string
	}{
		{empty, "accepted"}, {modState(), "under-review"}, {settings(int32(0), "group"), "accepted"}, {settings(int64(0), "event"), "under-review"}, {settings(1, "group"), "under-review"}, {settings(nil, "group"), "accepted"},
	} {
		db := testdb.Offline(t, tc.state, empty, w, w, w, w)
		if code := RegisterGroup(t.Context(), db.DB, bson.M{"_id": "g"}); code != 200 {
			t.Fatal(code, db.Commands)
		}
		if db.Commands[2].Lookup("updates", "0", "u", "$push", "pending", "item", "status").StringValue() != tc.status {
			t.Fatal(db.Commands)
		}
	}
	pending := func(item any) bson.D { return modState(bson.M{"commandId": "submit:group:g", "item": item}) }
	group := bson.M{"category": "group", "_id": "group:g", "sourceId": "g", "status": "accepted"}
	for _, tc := range []struct {
		steps  []bson.D
		status int
	}{
		{[]bson.D{pending(nil)}, 503}, {[]bson.D{pending(group), testdb.DuplicateKey(), w, w}, 200},
		{[]bson.D{empty, modRows(bson.M{"deleted": true})}, 410}, {[]bson.D{fullQueue(), empty}, 503},
		{slices.Repeat([]bson.D{empty, empty, testdb.Written(0)}, 10), 409},
		{[]bson.D{empty, empty, testdb.DuplicateKey(), empty, modRows(group), w}, 200},
	} {
		db := testdb.Offline(t, tc.steps...)
		if code := RegisterGroup(t.Context(), db.DB, bson.M{"_id": "g"}); code != tc.status || len(db.Commands) != len(tc.steps) {
			t.Fatal(code, db.Commands)
		}
	}
}

func TestRemoveFeedQueue(t *testing.T) {
	empty, fail, w := modRows(), testdb.Failure(), testdb.Written(1)
	item := bson.M{"_id": "feed:f", "category": "feed", "sourceId": "f", "ownerUserId": "u", "version": 1, "status": "accepted"}
	saved := modRows(item)
	deleted := modRows(bson.M{"ownerUserId": "u", "deleted": true})
	pending := func(command string, row bson.M) bson.D { return modState(bson.M{"commandId": command, "item": row}) }
	for _, tc := range []struct {
		steps []bson.D
		code  int
	}{
		{[]bson.D{pending("other", bson.M{"_id": "feed:f"})}, 403}, {[]bson.D{pending("other", item)}, 409},
		{[]bson.D{pending("remove:feed:f", item), w, w, empty, w}, 200},
		{[]bson.D{empty, empty}, 404}, {[]bson.D{empty, fail}, 503}, {[]bson.D{empty, modRows(bson.M{})}, 403},
		{[]bson.D{empty, modRows(bson.M{"ownerUserId": "u", "workspaceGroupId": "other"}), empty, empty}, 404},
		{[]bson.D{empty, deleted, fail}, 503}, {[]bson.D{empty, deleted, empty}, 200},
		{[]bson.D{fullQueue(), saved}, 503}, {[]bson.D{empty, modRows(bson.M{"ownerUserId": "u"})}, 503},
		{[]bson.D{empty, saved, fail}, 503}, {slices.Repeat([]bson.D{empty, saved, testdb.Written(0)}, 10), 409},
		{[]bson.D{empty, saved, w, w, w, empty, w}, 200},
	} {
		db := testdb.Offline(t, tc.steps...)
		out, code := removeFeed(t.Context(), db.DB, "f", "u", "")
		if code != tc.code || len(db.Commands) != len(tc.steps) || code == 200 && out["revision"] != int64(0) {
			t.Fatal(tc.code, code, out, db.Commands)
		}
	}
}
