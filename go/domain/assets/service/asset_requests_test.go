package service

import (
	"context"
	"errors"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func TestAssetProjectRequests(t *testing.T) {
	id := bson.NewObjectID()
	if requestID(bson.M{"_id": id}) != id.Hex() || len(assetRequests(bson.M{"requests": bson.A{42}})) != 0 {
		t.Fatal("request parsing")
	}
	ctx := t.Context()
	for _, a := range []bson.M{nil, {"assetId": "a"}} {
		if err := projectAssetRequests(ctx, nil, nil, a); err != nil {
			t.Fatal(err)
		}
	}
	if err := projectAssetRequests(ctx, testdb.Offline(t, assetRows()).DB, nil, assetWithRequests()); err != nil {
		t.Fatal(err)
	}
	old := assetWithRequests(bson.M{}, bson.M{"id": "stale"}, bson.M{"id": "r"})
	old["ownerUserId"] = "previous"
	cur := assetWithRequests(bson.M{}, bson.M{"id": "r"}, bson.M{"id": "new", "note": "Promoted to asset manager."}, bson.M{"id": "normal"})
	ack := testdb.Written(1)
	prior := assetRows(bson.M{"_id": "a:request:r", "createdDate": "first", "menuActions": bson.A{"revokeManager"}})
	steps := []bson.D{ack, prior, testdb.Written(3), ack}
	for i := range steps {
		db := testdb.Offline(t, append(steps[:i:i], testdb.Failure())...)
		if err := projectAssetRequests(ctx, db.DB, old, cur); err == nil {
			t.Fatal(i)
		}
	}
	db := testdb.Offline(t, steps...)
	if err := projectAssetRequests(ctx, db.DB, old, cur); err != nil {
		t.Fatal(err)
	}
	if db.Commands[0].Lookup("deletes", "0", "q", "ownerUserId").StringValue() != "previous" || db.Commands[3].Lookup("deletes", "0", "q", "_id", "$in", "0").StringValue() != "a:request:stale" {
		t.Fatal(db.Commands)
	}
	writes := db.Commands[2]
	if writes.Lookup("updates", "0", "u", "createdDate").StringValue() != "first" || writes.Lookup("updates", "0", "u", "menuActions", "0").StringValue() != "makeManager" || writes.Lookup("updates", "1", "u", "menuActions", "0").StringValue() != "revokeManager" {
		t.Fatal(writes)
	}
}

func TestAssetProjectionCancellations(t *testing.T) {
	pending := borrowRequest("u", "pending")
	another := borrowRequest("u", "pending")
	another["id"] = "sibling"
	noStage := bson.M{"requestKind": "borrow", "status": "pending", "booking": bson.M{"eventId": "e"}}
	old := assetWithRequests(pending, pending, noStage, bson.M{"requestKind": "borrow", "status": "pending"}, borrowRequest("", "pending"), bson.M{}, borrowRequest("v", "accepted"))
	for _, tc := range []struct {
		name  string
		next  bson.M
		reads int
	}{
		{"deleted once", assetWithRequests(borrowRequest("u", "D")), 3},
		{"same request", assetWithRequests(pending), 2},
		{"sibling remains", assetWithRequests(another), 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := assetDB(t)
			if err := syncAssetRequestProjection(t.Context(), db.DB, old, tc.next); err != nil {
				t.Fatal(err)
			}
			// Metrics and counters each read the scope. Only the last cancellation also checks the assignment.
			n := 0
			for _, cmd := range db.Commands {
				if cmd.Lookup("find").String() == "\"activityResources\"" {
					n++
				}
			}
			if n != tc.reads {
				t.Fatal(n, db.Commands)
			}
		})
	}
	for _, steps := range [][]bson.D{{testdb.Failure()}, {assetRows(), testdb.Written(1), testdb.Failure()}, {assetRows(), testdb.Written(1), assetRows(), testdb.Failure()}} {
		if err := syncAssetRequestProjection(t.Context(), testdb.Offline(t, steps...).DB, old, assetWithRequests()); err == nil {
			t.Fatal("expected projection failure")
		}
	}
}

func TestAssetDeleteRequests(t *testing.T) {
	ctx := t.Context()
	ids := []string{"a", "a"}
	users := []string{"u"}
	noMatch := borrowRequest("v", "accepted")
	noMatch["id"] = "other"
	row := assetWithRequests(borrowRequest("u", "accepted"), noMatch, bson.M{"status": "D"})
	rows := assetRows(assetWithRequests(), row)
	for _, tc := range []struct {
		ids, users []string
		event      string
	}{{ids, nil, "e"}, {ids, users, ""}, {nil, users, "e"}} {
		if got, err := DeleteEventAssignmentRequests(ctx, nil, tc.ids, tc.users, tc.event, "", "", nil); err != nil || len(got) != 0 {
			t.Fatal(got, err)
		}
	}
	for _, steps := range [][]bson.D{{testdb.Failure()}, {rows, testdb.Failure()}, {rows, testdb.Written(0)}, {rows, testdb.Written(1), testdb.Failure()}} {
		if _, err := DeleteEventAssignmentRequests(ctx, testdb.Offline(t, steps...).DB, ids, users, "e", "", "now", nil); err == nil {
			t.Fatal("expected failure")
		}
	}
	for _, fail := range []bool{false, true} {
		db := assetDB(t, rows)
		var owner string
		refresh := func(_ context.Context, _ *mongo.Database, id string) error {
			owner = id
			if fail {
				return errors.New("refresh")
			}
			return nil
		}
		got, err := DeleteEventAssignmentRequests(ctx, db.DB, ids, users, "e", "", "", refresh)
		if owner != "owner" || (err != nil) != fail || !fail && (len(got) != 1 || got[0] != "a") {
			t.Fatal(got, owner, err)
		}
		update := db.Commands[1].Lookup("updates", "0", "u", "$set").Document()
		if update.Lookup("requests", "0", "status").StringValue() != "D" || update.Lookup("requests", "1", "status").StringValue() != "accepted" || update.Lookup("updatedUser").StringValue() != "owner" {
			t.Fatal(update)
		}
	}
	for _, tc := range [][3]string{{"", "e", "s"}, {"x", "", "s"}, {"x", "e", ""}} {
		if err := DeleteAssignmentScopeRequests(ctx, nil, tc[0], ids, tc[1], tc[2], "", "", nil); err != nil {
			t.Fatal(err)
		}
	}
	other := bson.M{"booking": bson.M{"eventId": "other", "subEventId": "s"}}
	for _, scope := range []string{"e", "e:slot:x"} {
		db := assetDB(t, assetRows(assetWithRequests(borrowRequest("u", "accepted"), other, bson.M{})))
		c := ResourceChanges(db.DB, nil, assetWork(db.DB).Refresh)
		if err := c.DeleteRequests(ctx, "owner", ids, scope, "s", "actor", "now"); err != nil {
			t.Fatal(err)
		}
		if db.Commands[1].Lookup("updates", "0", "u", "$set", "requests", "0", "status").StringValue() != "D" {
			t.Fatal(db.Commands[1])
		}
	}
}

func TestDeduplicateAssetRequests(t *testing.T) {
	pending, approved := borrowRequest("u", "pending"), borrowRequest("u", "accepted")
	delete(pending, "id")
	delete(approved, "id")
	rows := deduplicateRequests([]bson.M{{"status": "deleted"}, {"status": "D", "id": "d"}, {"status": "D", "id": "d", "name": "last"}, pending, approved, pending, approved, {}, {"userId": "v"}, {"userId": "v", "booking": bson.M{"eventId": "e"}}})
	if len(rows) != 4 || rows[0].(bson.M)["name"] != "last" || rows[1].(bson.M)["status"] != "accepted" {
		t.Fatal(rows)
	}
}

func TestSyncAssetMembers(t *testing.T) {
	ctx := t.Context()
	owner := bson.M{"userId": "owner"}
	current := assetWithRequests(bson.M{"id": "manual", "requestKind": "manual"}, bson.M{"userId": "unknown", "id": "unknown"}, bson.M{"id": "old", "status": "D"}, borrowRequest("u", "pending"), bson.M{"id": "gone", "userId": "gone"})
	members := []bson.M{{}, owner, {"userId": "u"}, {"userId": "u", "status": "pending"}, {"userId": "gone", "status": "removed"}, {"userId": "v", "requestKind": "waitlist-invite"}, {"userId": "z", "status": "deleted"}, {"userId": "y", "requestKind": "invite"}, {"userId": "x"}}
	for _, steps := range [][]bson.D{{testdb.Failure()}, {assetRows(owner), testdb.Failure()}} {
		if err := SyncRequestsFromMembers(ctx, testdb.Offline(t, steps...).DB, current, members); err == nil {
			t.Fatal("expected failure")
		}
	}
	db := assetDB(t, assetRows(bson.M{"userId": "u", "name": "U", "gender": "woman"}, bson.M{"userId": "v", "gender": "man"}))
	if err := SyncRequestsFromMembers(ctx, db.DB, current, members); err != nil {
		t.Fatal(err)
	}
	rows, _ := db.Commands[1].Lookup("updates", "0", "u", "$set", "requests").Array().Values()
	if len(rows) != 8 || rows[1].Document().Lookup("status").StringValue() != "D" || rows[4].Document().Lookup("gender").StringValue() != "woman" || rows[5].Document().Lookup("requestKind").StringValue() != "invite" || rows[7].Document().Lookup("requestKind").StringValue() != "borrow" {
		t.Fatal(rows)
	}
}
