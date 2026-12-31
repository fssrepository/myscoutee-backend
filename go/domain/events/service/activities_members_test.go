package service

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func eventPermission(allowed bool) []bson.D {
	actor := eventRows()
	if allowed {
		actor = eventRows(bson.M{"creatorUserId": "u"})
	}
	return []bson.D{eventRows(), actor, eventRows(bson.M{"resourceType": "event", "permission": "view", "required": bson.A{"actorCanManageEvent"}}), eventRows()}
}

func TestMemberSummary(t *testing.T) {
	fail, none := testdb.Failure(), eventRows()
	user := bson.M{"userId": "u"}
	legacy := eventRows(bson.M{"userId": "host", "ownerType": "event"})
	for _, tc := range []struct {
		name, kind, id string
		steps          []bson.D
		status         int
		visible        bool
	}{
		{"missing", "event", "", nil, 200, false}, {"unknown", "other", "e", nil, 200, false},
		{"access", "event", "e", []bson.D{fail}, 503, false}, {"denied", "event", "e", eventPermission(false), 200, false},
		{"members", "event", "e", append(eventPermission(true), none, fail), 503, false},
		{"managers", "event", "e", append(eventPermission(true), none, legacy, fail), 503, false},
		{"summary", "event", "e", append(eventPermission(true), none, legacy, none), 200, true},
		{"asset", "asset", "a", []bson.D{eventRows(bson.M{"ownerUserId": "u"}), none}, 200, true},
		{"absent", "asset", "a", []bson.D{none, none}, 200, true},
		{"group", "group", "g", []bson.D{none}, 200, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			result, status := MemberSummary(t.Context(), db.DB, user, dto.MemberOwner{Kind: tc.kind, ID: tc.id})
			if status != tc.status || (result != nil) != tc.visible || len(db.Commands) != len(tc.steps) || tc.visible && result["ownerId"] != tc.id {
				t.Fatal(status, result, len(db.Commands))
			}
		})
	}
}

func TestRosterRoles(t *testing.T) {
	ctx := t.Context()
	settings := bson.M{"car": bson.M{"": bson.M{}, "a": bson.M{"addedByUserId": "adder"}}}
	resources := eventRows(bson.M{"ownerId": "e", "assetOwnerUserId": "empty", "assetAssignmentIds": bson.M{"car": bson.A{}}},
		bson.M{"ownerId": "e", "assetSettingsByType": settings},
		bson.M{"ownerId": "e", "assetOwnerUserId": "supplies", "supplyContributionEntriesByAssetId": bson.M{"": bson.A{1}, "b": bson.A{}, "a": bson.A{1}}},
		bson.M{"ownerId": "e", "assetOwnerUserId": "assigned", "assetAssignmentIds": bson.M{"car": bson.A{"a"}}})
	managers, err := loadEventManagers(ctx, testdb.Offline(t, resources).DB, "e")
	if err != nil || len(managers) != 3 || !managers["supplies"] || !managers["assigned"] || !managers["adder"] {
		t.Fatal(managers, err)
	}
	for _, tc := range []struct{ owner, uid, want string }{
		{"asset", "u", "Manager"}, {"asset", "a", "Member"}, {"event", "creator", "Admin"}, {"event", "a", "Admin"}, {"event", "adder", "Manager"}, {"event", "u", "Member"},
	} {
		resource := bson.M{"ownerUserId": "u", "creatorUserId": "creator", "admins": bson.A{"a"}}
		if got := roleOf(bson.M{"ownerType": tc.owner, "userId": tc.uid}, resource, managers); got != tc.want {
			t.Fatal(tc, got)
		}
	}
	old := bson.M{"status": "A", "updatedDate": "2020-01-01"}
	if got := preferredMemberEvent([]bson.M{nil, {}, old, {"status": "A", "updatedDate": "2026-01-01"}, old, {"status": "D"}}); got["updatedDate"] != "2026-01-01" {
		t.Fatal(got)
	}
	records := eventRows(bson.M{"role": "Member", "userId": "u"}, bson.M{"role": "Member", "userId": "v", "actionAtIso": "2026-01-01"}, bson.M{"role": "Member", "status": "pending", "userId": "w"}, bson.M{"role": "Member", "status": "I", "userId": "i"})
	for _, tc := range []struct {
		scope string
		want  []string
	}{{"accepted", []string{"v", "u"}}, {"pending", []string{"w"}}, {"all", []string{"v", "u", "w", "i"}}} {
		if ids, err := NotificationAudience(ctx, testdb.Offline(t, eventRows(), records).DB, "e", tc.scope); err != nil || !slices.Equal(ids, tc.want) {
			t.Fatal(ids, err)
		}
	}
	if _, err := NotificationAudience(ctx, testdb.Offline(t, testdb.Failure()).DB, "e", "all"); err == nil {
		t.Fatal("lookup")
	}
	if err := saveEventMembers(ctx, testdb.Offline(t, testdb.Failure()).DB, "e", true, nil); err == nil {
		t.Fatal("save")
	}
	if err := saveEventMembers(ctx, testdb.Offline(t, testdb.Written(1)).DB, "e", false, bson.M{"full": true}); err != nil {
		t.Fatal(err)
	}
}

func TestRosterSync(t *testing.T) {
	r := SyncRoster([]bson.M{{"id": "a", "revision": "1"}, {"id": "b", "revision": "2"}, {"id": "c"}}, []dto.KnownMember{{ID: "a", Revision: "1"}, {ID: "b", Revision: "1"}, {ID: "d"}})
	if r["total"] != 3 || !slices.Equal(r["removedIds"].([]string), []string{"d"}) || len(r["upserts"].([]bson.M)) != 2 || r["upserts"].([]bson.M)[0]["id"] != "b" {
		t.Fatal(r)
	}
}

func TestCreatorAdminRepair(t *testing.T) {
	fail, ok, none := testdb.Failure(), testdb.Written(1), eventRows()
	a := EventAction{ID: "e", Event: bson.M{"creatorUserId": "c", "startAtIso": "then"}}
	if changed, status := (&EventAction{}).EnsureCreatorAdmin(t.Context(), nil, ReopeningEffects{}, nil, EventLifecycleWork{}); changed || status != 200 {
		t.Fatal(changed, status)
	}
	admin := func(key string) bson.D { return eventRows(bson.M{"role": "Admin", key: "x"}) }
	all := []bson.D{none, ok, none, none, none, ok, none}
	for _, tc := range []struct {
		name   string
		steps  []bson.D
		status int
	}{
		{"lookup", []bson.D{fail}, 503}, {"current", []bson.D{admin("_id")}, 200},
		{"duplicate", []bson.D{eventRows(bson.M{"status": "pending"}), testdb.DuplicateKey()}, 409},
		{"write", []bson.D{eventRows(bson.M{"role": "Member"}), fail}, 503},
		{"members", []bson.D{admin("pendingSource"), ok}, 503}, {"finish", []bson.D{admin("requestKind"), ok}, 503},
		{"reconcile", []bson.D{admin("invitedByUserId"), ok, fail}, 503}, {"roster", []bson.D{none, ok, none, fail}, 503},
		{"refresh", all, 503}, {"created", all, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			fault := func(step string) error {
				if tc.name == step {
					return errors.New(step)
				}
				return nil
			}
			effects := ReopeningEffects{MembersChanged: func(context.Context, *mongo.Database, string, string) error { return fault("members") }}
			finish := func(context.Context, *mongo.Database, string, string, bool) error { return fault("finish") }
			work := EventLifecycleWork{Refresh: func(context.Context, *mongo.Database, string) error { return fault("refresh") }}
			changed, status := a.EnsureCreatorAdmin(t.Context(), db.DB, effects, finish, work)
			if status != tc.status || changed != (tc.name == "created") || len(db.Commands) != len(tc.steps) {
				t.Fatal(changed, status, len(db.Commands))
			}
			if changed {
				u := db.Commands[1].Lookup("updates", "0", "u").Document()
				if u.Lookup("$setOnInsert", "metAtIso").StringValue() != "then" || u.Lookup("$set", "role").StringValue() != "Admin" || u.Lookup("$set", "metAtIso").Type != 0 {
					t.Fatal(u)
				}
			}
		})
	}
}

func TestSyncAcceptedMembers(t *testing.T) {
	fail, ok := testdb.Failure(), testdb.Written(1)
	managers := eventRows(bson.M{"ownerId": "e", "assetOwnerUserId": "v", "assetAssignmentIds": bson.M{"car": bson.A{"a"}}})
	rows := []bson.M{{}, {"userId": "admin", "role": "Admin", "syncKey": "admin"}, {"userId": "manager", "role": "Manager", "status": "pending", "invitedByUserId": "a"}, {"userId": "v", "status": "deleted"}, {"userId": "former"}, {"userId": "protected", "status": "suppressed"}}
	for _, tc := range []struct {
		name, kind string
		ids        []string
		prev       []bson.M
		steps      []bson.D
		status     int
	}{
		{"none", "group", nil, nil, nil, 200}, {"suppressed", "event", []string{"protected"}, rows, nil, 409},
		{"managers", "event", nil, nil, []bson.D{fail}, 503},
		{"duplicate", "group", []string{"u"}, nil, []bson.D{testdb.DuplicateKey()}, 409},
		{"write", "group", []string{"u"}, nil, []bson.D{fail}, 503},
		{"raced", "group", nil, rows, []bson.D{ok}, 409},
		{"insert", "group", []string{"u"}, nil, []bson.D{ok}, 200},
		{"update", "event", []string{"admin", "manager", "v"}, rows, []bson.D{managers, testdb.Written(4)}, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			status := syncAcceptedOwnerMembers(t.Context(), db.DB, tc.kind, "e", "actor", tc.ids, tc.prev, "now")
			if status != tc.status || len(db.Commands) != len(tc.steps) {
				t.Fatal(status, len(db.Commands))
			}
			if tc.name == "update" {
				if db.Commands[1].Lookup("updates", "2", "u", "$set", "role").StringValue() != "Manager" || db.Commands[1].Lookup("updates", "1", "u", "$set", "invitedByUserId").StringValue() != "a" {
					t.Fatal(db.Commands)
				}
			}
		})
	}
}
