package service

import (
	"context"
	"errors"
	"slices"
	"testing"

	shared "github.com/fssrepository/myscoutee-backend/go/common/dto"
	assets "github.com/fssrepository/myscoutee-backend/go/domain/assets/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func TestManagedResourceCleanup(t *testing.T) {
	ctx := t.Context()
	none, fail, ok := eventRows(), testdb.Failure(), testdb.Written(1)
	items := bson.A{nil, bson.M{"userId": "z"}, bson.M{"userId": "b", "addedAtIso": "2026-01-01T10:00:00Z"}, bson.M{"userId": "a", "addedAtIso": "2026-01-01T10:00:00Z"}, bson.M{"userId": "x", "addedAtIso": "2026-01-01T10:00:00Z"}, bson.M{"userId": "v"}}
	if supplyManager(items, "fallback") != "a" || supplyManager(nil, "fallback") != "fallback" {
		t.Fatal("oldest contributor")
	}
	r := resourceFixture()
	resourceMap(r, "assetAssignmentIds")["Supplies"] = bson.A{"old", "empty", "kept"}
	resourceMap(r, "assetSettingsByType")["Supplies"] = bson.M{"old": bson.M{"routes": bson.A{"x"}, "routeEnabled": true}, "kept": bson.M{"addedByUserId": "other"}}
	r["supplyContributionEntriesByAssetId"] = bson.M{"old": bson.A{bson.M{"userId": "u", "quantity": 1}, bson.M{"userId": "v", "quantity": 2}, bson.M{"quantity": 0}}, "new": bson.A{bson.M{"quantity": 3, "userId": "w"}}}
	removed, changed := cleanupManagers(r, []string{"u"})
	if !changed || !slices.Equal(removed, []string{"car"}) || resourceManager(r, "Supplies", "old") != "v" || resourceManager(r, "Supplies", "new") != "w" || !slices.Equal(resourceMap(r, "assetAssignmentIds")["Supplies"].(bson.A), bson.A{"old", "kept", "new"}) {
		t.Fatal(r, removed)
	}
	for i, steps := range [][]bson.D{nil, {fail}, {ok, none, none, none, none, none}} {
		db := testdb.Offline(t, steps...)
		users := []string{"u"}
		if i == 0 {
			users = nil
		}
		gone, change, err := CleanupManagedResources(ctx, db.DB, resourceFixture(), users, "u", "now", nil)
		if (err != nil) != (i == 1) || change != (i == 2) || change && !slices.Equal(gone, []string{"car"}) || len(db.Commands) != len(steps) {
			t.Fatal(i, gone, change, err, len(db.Commands))
		}
	}
}
func TestResourceNotifications(t *testing.T) {
	ctx := t.Context()
	fail, none, participants := testdb.Failure(), eventRows(), mingleMembers("u", "v")
	r := resourceFixture()
	if _, err := resourceParticipants(ctx, testdb.Offline(t, fail).DB, "e:s:g", "s"); err == nil {
		t.Fatal("scope")
	}
	for _, tc := range []struct {
		owner, kind, id string
		steps           []bson.D
	}{
		{"e:s:g", "event", "random-room:e:s:g", []bson.D{eventRows(bson.M{})}},
		{"e:s:g", "group", "e:s:g", []bson.D{none, eventRows(bson.M{})}},
		{"e:s:g", "group", "g", []bson.D{none, none}}, {":s:g", "event", ":s:g", nil}, {"e:s:", "event", "e", nil},
	} {
		k, id, err := resourceMemberOwner(ctx, testdb.Offline(t, tc.steps...).DB, tc.owner, "s")
		if err != nil || k != tc.kind || id != tc.id {
			t.Fatal(tc, k, id, err)
		}
	}
	asset := eventRows(bson.M{"assetId": "car", "title": "Car", "requests": bson.A{bson.M{}, bson.M{"userId": "x", "status": "removed", "booking": bson.M{"eventId": "e", "subEventId": "main-event:e"}}, bson.M{"userId": "p", "status": "pending", "booking": bson.M{"eventId": "e", "subEventId": "main-event:e"}}}})
	for i, steps := range [][]bson.D{{fail}, {asset, none, fail}, {asset, none, none, fail}, {asset, none, none, none, participants}, {asset, none, none, none, participants}} {
		d := &eventDelivery{fail: i == 3}
		db := testdb.Offline(t, steps...)
		err := notifyRemovedAssets(ctx, db.DB, d, r, [][2]string{{"car", "Transport"}}, "u", "now")
		if (err == nil) != (i == 4) || len(db.Commands) != len(steps) {
			t.Fatal(i, err, len(db.Commands))
		}
		if i == 4 && (len(d.intents) != 1 || !slices.Equal(d.intents[0].RecipientUserIDs, []string{"v", "p"}) || d.intents[0].Payload["assetTitle"] != "Car") {
			t.Fatal(d)
		}
	}
	changes := []supplyNotice{{asset: "s"}, {asset: "s", action: "added", entry: "i", quantity: 2}}
	for i, steps := range [][]bson.D{{fail}, {none, mingleMembers("u")}, {none, participants, fail}, {none, participants, none}, {none, participants, eventRows(bson.M{"title": "Party"})}} {
		db := testdb.Offline(t, steps...)
		d := &eventDelivery{fail: i == 3}
		err := notifySupplies(ctx, db.DB, d, changes, r, "u", nil)
		if (err != nil) != (i == 0 || i == 2 || i == 3) || len(db.Commands) != len(steps) {
			t.Fatal(i, err)
		}
		if i == 4 && (len(d.intents) != 2 || d.intents[1].Payload["quantity"] != "2" || d.intents[0].Type != "event-supplies-open") {
			t.Fatal(d)
		}
	}
}
func TestReadGroupResources(t *testing.T) {
	ctx := t.Context()
	none, fail, ok := eventRows(), testdb.Failure(), testdb.Written(1)
	found := eventRows(bson.M{"status": "accepted"})
	type request = shared.ActivitySubEventResourceReadRequest
	q := request{OwnerID: "e:s:g", SubEventID: "s", ResourceType: " supplies "}
	for _, tc := range []struct {
		owner, sub, kind, uid string
		code                  int
	}{
		{"e", "s", "Supplies", "u", 400}, {"e::g", "", "Supplies", "u", 400}, {":s:g", "s", "Supplies", "u", 400}, {"e:s:", "s", "Supplies", "u", 400},
		{"e:s:g", "s", "unknown", "u", 400}, {"e:s:g.", "s", "Supplies", "u", 400}, {"e:s:g", "s", "Supplies", "$u", 400}, {"e:s:g", "s", "Supplies", "", 401},
	} {
		if _, code := MarkResourceRead(ctx, nil, bson.M{"userId": tc.uid}, request{OwnerID: tc.owner, SubEventID: tc.sub, ResourceType: tc.kind}); code != tc.code {
			t.Fatal(tc, code)
		}
	}
	for _, tc := range []struct {
		code  int
		steps []bson.D
	}{
		{503, []bson.D{fail}}, {403, eventPermission(false)}, {503, append(eventPermission(true), fail)}, {503, append(eventPermission(true), found, fail)},
		{403, append(eventPermission(true), found, none)}, {503, append(eventPermission(true), found, found, fail)}, {404, append(eventPermission(true), found, found, testdb.Written(0))}, {200, append(eventPermission(true), found, found, ok)},
	} {
		db := testdb.Offline(t, tc.steps...)
		receipt, code := MarkResourceRead(ctx, db.DB, bson.M{"userId": "u"}, q)
		if code != tc.code || len(db.Commands) != len(tc.steps) || code == 200 && db.Commands[6].Lookup("updates", "0", "u", "$set", "groupResourceReadAtByUserId.g.u.Supplies").StringValue() != receipt.ReadAtISO {
			t.Fatal(code, receipt, len(db.Commands))
		}
	}
}
func TestSupplyContributionPage(t *testing.T) {
	ctx := t.Context()
	user := bson.M{"userId": "u"}
	if p, code := SupplyContributions(ctx, nil, user, "", "", "", -1, 80); code != 200 || p.Page != 0 || p.PageSize != 60 {
		t.Fatal(p, code)
	}
	if _, code := SupplyContributions(ctx, nil, user, "", "s", "a", 0, 1); code != 400 {
		t.Fatal(code)
	}
	entries := eventRows(bson.M{"entries": bson.A{"bad", bson.M{"userId": "x", "addedAtIso": "2"}, bson.M{"userId": "v", "quantity": 3, "addedAtIso": "1"}}})
	for i, steps := range [][]bson.D{{testdb.Failure()}, {entries, testdb.Failure()}, {entries, eventRows(bson.M{"userId": "v", "name": "Viewer", "age": 32})}} {
		db := testdb.Offline(t, append(eventPermission(true), steps...)...)
		p, code := SupplyContributions(ctx, db.DB, user, "e", "s", "a", 1, 1)
		if i < 2 && code != 503 || i == 2 && (code != 200 || p.Total != 2 || len(p.Items) != 1 || *p.Items[0].Name != "Viewer" || *p.Items[0].Age != 32) {
			t.Fatal(p, code)
		}
	}
}
func resourceCards(fail bool) ReferencedAssets {
	return func(context.Context, *mongo.Database, string, []string) ([]assets.AssetDetail, error) {
		if fail {
			return nil, errors.New("details")
		}
		return []assets.AssetDetail{{ID: "car", Type: new("Transport")}, {ID: "other"}}, nil
	}
}
func TestResourceStateVisibility(t *testing.T) {
	ctx := t.Context()
	user := bson.M{"userId": "u"}
	own, none, fail := eventRows(resourceFixture()), eventRows(), testdb.Failure()
	card := resourceCards(false)
	if _, code := card.Scope(ctx, nil, user, "e", ""); code != 400 {
		t.Fatal(code)
	}
	if _, code := card.States(ctx, nil, user, "", "s", new("u")); code != 400 {
		t.Fatal(code)
	}
	if _, code := card.States(ctx, nil, user, "e", "", new("u")); code != 400 {
		t.Fatal(code)
	}
	for _, tc := range []struct {
		name, id      string
		steps         []bson.D
		status, count int
	}{
		{"blank", "", eventPermission(true), 200, 0}, {"missing", "u", []bson.D{none}, 200, 0}, {"own query", "u", []bson.D{fail}, 503, 0},
		{"denied", "u", append([]bson.D{own}, eventPermission(false)...), 403, 0}, {"own", "u", append([]bson.D{own}, eventPermission(true)...), 200, 1},
		{"other", "v", eventPermission(false), 403, 0}, {"cards", "v", append(eventPermission(true), own), 503, 0},
	} {
		db := testdb.Offline(t, tc.steps...)
		states, code := resourceCards(tc.name == "cards").States(ctx, db.DB, user, "e", "s", &tc.id)
		if code != tc.status || len(states) != tc.count || len(db.Commands) != len(tc.steps) {
			t.Fatal(tc.name, code, states)
		}
	}
	db := testdb.Offline(t, append(eventPermission(true), eventRows(resourceFixture(), bson.M{"assetOwnerUserId": "a"}))...)
	scope, code := card.Scope(ctx, db.DB, user, "e", "s")
	if code != 200 || len(scope.VisibleStates) != 2 || scope.VisibleStates[0].AssetOwnerUserID != "a" || len(scope.ViewerState.FallbackAssetCardsByType["Transport"]) != 1 {
		t.Fatal(scope, code)
	}
}
