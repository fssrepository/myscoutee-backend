package service

import (
	"slices"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestInviteEventAccess(t *testing.T) {
	fail, none, ok := testdb.Failure(), eventRows(), testdb.Written(1)
	u := bson.M{"userId": "u"}
	e := eventRows(bson.M{"sourceId": "e", "creatorUserId": "u"})
	people := eventRows(u, bson.M{"userId": "v"})
	for _, tc := range []struct {
		name, id string
		steps    []bson.D
		status   int
	}{
		{"empty", "", nil, 400}, {"policy", "e", []bson.D{fail}, 503}, {"denied", "e", eventPermission(false), 403},
		{"resource", "e", append(eventPermission(true), fail), 503},
		{"details", "e", append(eventPermission(true), e, fail), 503},
		{"invite", "e", append(eventPermission(true), e, e, none, people, none, ok, ok, e, none, ok), 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			r, status := InviteEventMembers(t.Context(), db.DB, u, tc.id, []string{"v"})
			if status != tc.status || len(db.Commands) != len(tc.steps) || status == 200 && !slices.Equal(r.Invited, []string{"v"}) {
				t.Fatal(status, r, len(db.Commands))
			}
		})
	}
}

func TestClaimInvitation(t *testing.T) {
	fail, none, ok := testdb.Failure(), eventRows(), testdb.Written(1)
	v := bson.M{"userId": "v"}
	people := eventRows(bson.M{"userId": "u"}, v)
	for _, tc := range []struct {
		name, claimed, owner, event string
		reusable                    bool
		steps                       []bson.D
		status                      int
		changed                     bool
	}{
		{"claimed", "other", "u", "e", false, nil, 403, false},
		{"event", "v", "u", "x", false, nil, 403, false},
		{"owner", "v", "x", "e", false, nil, 403, false},
		{"read", "v", "u", "e", false, []bson.D{fail}, 503, false},
		{"unknown", "v", "u", "e", false, []bson.D{none, none}, 409, false},
		{"member", "v", "u", "e", false, []bson.D{eventRows(v), people}, 200, false},
		{"reusable", "v", "x", "e", true, []bson.D{none, people, none, ok, ok, none, none, ok}, 200, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			invite := bson.M{"ownerUserId": "u", "claimedUserId": tc.claimed, "eventId": "e", "reusable": tc.reusable}
			changed, status := ClaimEventMember(t.Context(), db.DB, invite, bson.M{"sourceId": tc.event, "ownerUserId": tc.owner}, "v")
			if status != tc.status || changed != tc.changed || len(db.Commands) != len(tc.steps) {
				t.Fatal(status, changed, len(db.Commands))
			}
		})
	}
}

func TestInviteCapacityAndRoles(t *testing.T) {
	none, ok, fail := eventRows(), testdb.Written(1), testdb.Failure()
	event := bson.M{"sourceId": "e", "capacityTotal": 2}
	people := eventRows(bson.M{"userId": "a"}, bson.M{"userId": "u"}, bson.M{"userId": "v"}, bson.M{"userId": "w"})
	for _, tc := range []struct {
		name   string
		steps  []bson.D
		status int
	}{
		{"profiles", []bson.D{none, fail}, 503},
		{"managers", []bson.D{none, people, fail}, 503},
		{"duplicate", []bson.D{none, people, none, testdb.DuplicateKey()}, 409},
		{"write", []bson.D{none, people, none, fail}, 503},
		{"race", []bson.D{none, people, none, testdb.Written(0)}, 409},
		{"request", []bson.D{none, people, none, ok, fail}, 503},
		{"refresh", []bson.D{none, people, none, ok, ok, fail}, 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			_, status := persistEventInvites(t.Context(), db.DB, "a", "e", []string{"u"}, event)
			if status != tc.status || len(db.Commands) != len(tc.steps) {
				t.Fatal(status, len(db.Commands))
			}
		})
	}
	current := eventRows(bson.M{}, bson.M{"userId": "a", "role": "Manager", "organizerOnly": true}, bson.M{"userId": "u", "status": "deleted", "role": "Manager", "organizerOnly": true, "syncKey": "kept"}, bson.M{"userId": "v", "status": "deleted", "role": "Admin"}, bson.M{"userId": "i", "status": "I"})
	db := testdb.Offline(t, current, people, none, testdb.Written(2), ok, none, none, ok)
	r, status := persistEventInvites(t.Context(), db.DB, "a", "e", []string{"u", "v", "w", "missing"}, event)
	if len(db.Commands) != 8 || status != 200 || !slices.Equal(r.Invited, []string{"u", "v"}) || len(r.Rejections) != 2 || r.Rejections[0]["reason"] != "capacity-full" || r.Rejections[1]["reason"] != "unknown" {
		t.Fatal(status, r)
	}
	if db.Commands[3].Lookup("updates", "0", "u", "$set", "syncKey").StringValue() != "kept" || db.Commands[3].Lookup("updates", "1", "u", "$set", "role").StringValue() != "Admin" {
		t.Fatal(db.Commands)
	}
	// Duplicate legacy rows must not count the same user twice.
	db = testdb.Offline(t, eventRows(bson.M{"userId": "u"}, bson.M{"userId": "u", "status": "deleted"}, bson.M{"userId": "a", "status": "pending", "requestKind": "join"}, bson.M{"userId": "v", "status": "pending", "requestKind": "invite"}), people, none, ok, ok, none, none, ok)
	if r, status = persistEventInvites(t.Context(), db.DB, "a", "e", []string{"u"}, event); status != 200 || len(r.Invited) != 1 {
		t.Fatal(status, r)
	}
	db = testdb.Offline(t, none, eventRows(bson.M{"userId": "a", "role": "Member"}), people, none, ok)
	if r, status = persistEventInvites(t.Context(), db.DB, "a", "e", []string{"u"}, nil); status != 200 || len(r.Invited) != 1 || len(db.Commands) != 5 {
		t.Fatal(status, r)
	}
}
