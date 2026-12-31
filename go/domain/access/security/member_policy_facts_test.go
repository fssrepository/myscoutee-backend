package security

import (
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestManageMembersUsesLatestWorkspaceEventAndAcceptedRole(t *testing.T) {
	member := func(role, status string) bson.D {
		return testdb.Rows("activityMembers", bson.M{"role": role, "status": status})
	}
	event := testdb.Rows("events", bson.M{"updatedDate": "2025-01-02T00:00:00Z", "creatorUserId": "me"}, bson.M{"updatedDate": "2025-01-03T00:00:00Z", "creatorUserId": "other"}, bson.M{"updatedDate": "2025-01-01T00:00:00Z", "creatorUserId": "me"})
	for _, tc := range []struct {
		name, kind, id, actor string
		allow, fail           bool
		steps                 []bson.D
	}{
		{"no id", "event", "", "me", false, false, nil}, {"no actor", "event", "id", "", false, false, nil},
		{"event lookup", "event", "id", "me", false, true, []bson.D{testdb.Failure()}},
		{"current creator", "event", "id", "other", true, false, []bson.D{event}},
		{"admin list", "event", "id", "me", true, false, []bson.D{testdb.Rows("events", bson.M{"admins": bson.A{"me"}})}},
		{"former owner", "event", "id", "me", false, false, []bson.D{event, member("Manager", "accepted")}},
		{"admin", "event", "id", "me", true, false, []bson.D{event, member(" Admin ", " Accepted ")}},
		{"membership lookup", "asset", "id", "me", false, true, []bson.D{testdb.Failure()}},
		{"absent", "asset", "id", "me", false, false, []bson.D{testdb.Rows("activityMembers")}},
		{"pending", "asset", "id", "me", false, false, []bson.D{member("Manager", "pending")}},
		{"asset manager", "asset", "id", "me", true, false, []bson.D{member("Manager", "accepted")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			allowed, err := CanManageMembers(t.Context(), db.DB, tc.kind, tc.id, tc.actor, "work")
			if allowed != tc.allow || (err != nil) != tc.fail || len(db.Commands) != len(tc.steps) {
				t.Fatal(allowed, err, db.Commands)
			}
			if tc.kind == "event" && len(tc.steps) > 0 && db.Commands[0].Lookup("filter", "workspaceGroupId").StringValue() != "work" {
				t.Fatal(db.Commands)
			}
		})
	}
}

func TestEventManagementAndTakeoverRequireSeparateFacts(t *testing.T) {
	me := bson.M{"userId": "me"}
	for _, tc := range []struct {
		name                       string
		user, event                bson.M
		role, state                string
		manage, accepted, takeover bool
	}{
		{"missing event", me, nil, "Admin", "accepted", false, true, false},
		{"blocked", bson.M{"userId": "me", "status": "B"}, nil, "Admin", "a", false, true, false},
		{"inactive profile", bson.M{"userId": "me", "profileStatus": "inactive"}, nil, "Member", "pending", false, false, false},
		{"creator", me, bson.M{"creatorUserId": "me"}, "", "", true, false, false},
		{"listed", me, bson.M{"admins": bson.A{"me"}, "status": "UR"}, "", "", true, false, true},
		{"manager", me, bson.M{"status": "UR"}, " Manager ", " ACCEPTED ", true, true, true},
		{"admin", me, bson.M{"status": "UR"}, "Admin", "accepted", true, true, false},
		{"member", me, bson.M{"status": "A"}, "Member", "accepted", false, true, false},
		{"pending manager", me, bson.M{"status": "UR"}, "Manager", "pending", false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			member := testdb.Rows("activityMembers")
			if tc.role != "" {
				member = testdb.Rows("activityMembers", bson.M{"role": tc.role, "status": tc.state})
			}
			event := testdb.Rows("events")
			if tc.event != nil {
				event = testdb.Rows("events", tc.event)
			}
			db := testdb.Offline(t, member, event)
			manage, accepted, canTake, err := eventMemberFacts(t.Context(), db.DB, "e", tc.user)
			if err != nil || manage != tc.manage || accepted != tc.accepted || canTake != tc.takeover {
				t.Fatal(manage, accepted, canTake, err)
			}
			if len(db.Commands) > 1 && db.Commands[1].Lookup("filter", "workspaceGroupId").Type != bson.TypeNull {
				t.Fatal(db.Commands)
			}
		})
	}
	for _, inputs := range []struct {
		id   string
		user bson.M
	}{{"", me}, {"e", nil}} {
		if ok, err := CanManageEvent(t.Context(), nil, inputs.id, inputs.user); ok || err != nil {
			t.Fatal(ok, err)
		}
		if ok, err := EventMemberAllowed(t.Context(), nil, "manage", inputs.id, inputs.user); ok || err != nil {
			t.Fatal(ok, err)
		}
	}
	for _, steps := range [][]bson.D{{testdb.Failure()}, {testdb.Rows("activityMembers"), testdb.Failure()}} {
		db := testdb.Offline(t, steps...)
		if ok, err := EventMemberAllowed(t.Context(), db.DB, "manage", "e", me); ok || err == nil {
			t.Fatal(ok, err)
		}
	}
}

func TestMemberPolicyChecksTargetProtection(t *testing.T) {
	event := bson.M{"sourceId": "e", "creatorUserId": "actor"}
	current := testdb.Rows("events", event)
	definition := func(fact string) bson.D {
		return testdb.Rows("accessPolicyDefinitions", bson.M{"resourceType": "event", "permission": "manage", "required": bson.A{fact}})
	}
	grants := testdb.Rows("accessGrants")
	db := testdb.Offline(t, testdb.Rows("activityMembers"), current, definition("actorCanManageEvent"), grants, testdb.Failure())
	if ok, err := EventMemberAllowed(t.Context(), db.DB, "manage", "e", bson.M{"userId": "actor"}); !ok || err != nil {
		t.Fatal(err)
	}
	if ok, err := CanApplyEventMemberAction(t.Context(), db.DB, "manage", event, "actor", "target", nil); ok || err == nil {
		t.Fatal(ok, err)
	}
	for _, tc := range []struct {
		target, status, role string
		allow                bool
	}{
		{"actor", "pending", "", false}, {"other", "accepted", "Admin", false}, {"other", "accepted", "Member", true}, {"other", "pending", "Admin", true},
	} {
		db := testdb.Offline(t, current, definition("subjectIsNotProtectedMember"), grants)
		ok, err := CanApplyEventMemberAction(t.Context(), db.DB, "manage", event, "actor", tc.target, bson.M{"role": tc.role, "status": tc.status})
		if ok != tc.allow || err != nil || db.Commands[2].Lookup("filter", "subjectUserId").StringValue() != tc.target {
			t.Fatal(tc, ok, err)
		}
	}
}
