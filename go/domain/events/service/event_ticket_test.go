package service

import (
	"slices"
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestTicketIssueCollisionExhausted(t *testing.T) {
	event := bson.M{"sourceId": "e", "status": "A", "ticketing": true}
	steps := []bson.D{eventRows(), eventRows(event), eventRows(bson.M{"userId": "u"})}
	for range 5 {
		steps = append(steps, testdb.DuplicateKey(), eventRows())
	}
	db := testdb.Offline(t, steps...)
	err := synchronizeTickets(t.Context(), db.DB, event, map[string]bool{"u": true}, "now")
	if err == nil || len(db.Commands) != len(steps) {
		t.Fatalf("no ticket after five collisions, got error %v and %d commands", err, len(db.Commands))
	}
}

func TestTicketSynchronization(t *testing.T) {
	ctx := t.Context()
	ok, dup, fail, none := testdb.Written(1), testdb.DuplicateKey(), testdb.Failure(), eventRows()
	e := bson.M{"sourceId": "e", "status": "A", "ticketing": true, "creatorUserId": "c"}
	current, member := eventRows(e), eventRows(bson.M{"userId": "u"})
	existing := eventRows(bson.M{"holderUserId": "u", "status": "A"}, bson.M{"holderUserId": "c", "status": "A"}, bson.M{"holderUserId": "other", "status": "active"}, bson.M{"status": "D"})
	eligible := map[string]bool{"u": true, "c": true}
	if err := EnsureTicketIndexes(ctx, testdb.Offline(t, ok).DB); err != nil {
		t.Fatal(err)
	}
	if ticketAdmin(e, "") {
		t.Fatal("empty holder")
	}
	for _, tc := range []struct {
		name  string
		event bson.M
		steps []bson.D
		fail  bool
	}{
		{"read", e, []bson.D{fail}, true}, {"revoke", e, []bson.D{existing, fail}, true}, {"keep", e, []bson.D{existing, ok}, false},
		{"disabled", nil, []bson.D{existing, ok}, false}, {"inactive", bson.M{"ticketing": true}, []bson.D{none}, false},
		{"event", e, []bson.D{none, fail}, true}, {"gone", e, []bson.D{none, none}, false},
		{"changed", e, []bson.D{none, eventRows(bson.M{"status": "A"})}, false},
		{"promoted", e, []bson.D{none, eventRows(bson.M{"status": "A", "ticketing": true, "admins": bson.A{"u"}})}, false},
		{"removed", e, []bson.D{none, current, none}, false}, {"member", e, []bson.D{none, current, fail}, true},
		{"insert", e, []bson.D{none, current, member, fail}, true},
		{"legacy", e, []bson.D{eventRows(bson.M{"status": "active", "holderUserId": "u"}), current, member, ok}, false},
		{"race", e, []bson.D{none, current, member, dup, member}, false}, {"verify", e, []bson.D{none, current, member, dup, fail}, true},
		{"retry", e, []bson.D{none, current, member, dup, none, ok}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			if err := synchronizeTickets(ctx, db.DB, tc.event, eligible, "now"); (err != nil) != tc.fail || len(db.Commands) != len(tc.steps) {
				t.Fatal(err, len(db.Commands))
			}
			if tc.name == "retry" {
				code := func(i int) string { return db.Commands[i].Lookup("documents", "0", "code").StringValue() }
				if normalizeTicket(code(5)) == "" || code(5) == code(3) {
					t.Fatal(db.Commands)
				}
			}
		})
	}
}

func TestEventTicketCheckIn(t *testing.T) {
	ctx := t.Context()
	const code = " tkt-12345678-ABCD-4000-8000-012345678901 "
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	actor := bson.M{"userId": "staff"}
	if r, _ := CheckIn(ctx, nil, code, nil, now); r.Reason != "not_authorized" {
		t.Fatal(r)
	}
	if r, _ := CheckIn(ctx, nil, "bad", actor, now); r.Reason != "invalid_code" {
		t.Fatal(r)
	}
	for _, ticket := range []bson.M{nil, {"usedAtIso": "2026-01-01T00:00:00Z"}, {"usedAtIso": "2026-01-01T00:00:00Z", "usedByUserId": "s"}} {
		if err := projectAttendance(ctx, nil, ticket); err != nil {
			t.Fatal(err)
		}
	}
	fail, none, ok := testdb.Failure(), eventRows(), testdb.Written(1)
	ticket := func(state string) bson.D {
		return eventRows(bson.M{"_id": "t", "eventId": "e", "holderUserId": "u", "status": state})
	}
	active := ticket("A")
	used := bson.M{"_id": "t", "eventId": "e", "holderUserId": "u", "status": "A", "usedAtIso": "2026-01-01T00:00:00Z", "usedByUserId": "staff"}
	event := eventRows(bson.M{}, bson.M{"status": "A", "ticketing": true, "updatedDate": "2025-01-01", "endAtIso": "2026-02-01T00:00:00Z"}, bson.M{"updatedDate": "2020-01-01"})
	staff := eventRows(bson.M{"creatorUserId": "staff"})
	member := eventRows(bson.M{"role": "Member"})
	before := func(e bson.D) []bson.D { return []bson.D{active, e, none, staff} }
	scan := func(rest ...bson.D) []bson.D { return slices.Concat(before(event), []bson.D{member}, rest) }
	race := eventValue(nil)
	for _, tc := range []struct {
		name, reason string
		steps        []bson.D
	}{
		{"missing", "not_found", []bson.D{none}}, {"ticket", "", []bson.D{fail}}, {"no event", "not_found", []bson.D{eventRows(bson.M{})}}, {"no holder", "not_found", []bson.D{eventRows(bson.M{"eventId": "e"})}},
		{"deleted", "revoked", []bson.D{ticket("D")}}, {"unknown", "not_found", []bson.D{ticket("B")}}, {"legacy", "event_unavailable", []bson.D{ticket("Active"), none}},
		{"event", "", []bson.D{active, fail}}, {"access", "", []bson.D{active, event, fail}}, {"forbidden", "not_authorized", []bson.D{active, event, none, none}},
		{"cancelled", "event_unavailable", before(eventRows(bson.M{"status": "A", "cancelledAtIso": "today"}))},
		{"disabled", "revoked", before(eventRows(bson.M{"status": "A"}))},
		{"admin", "revoked", before(eventRows(bson.M{"status": "A", "ticketing": true, "creatorUserId": "u"}))},
		{"left", "revoked", append(before(event), none)}, {"member", "", append(before(event), fail)},
		{"reuse", "already_used", []bson.D{eventRows(used), event, none, staff, member, ok}},
		{"expired", "expired", append(before(eventRows(bson.M{"status": "A", "ticketing": true, "expired": true})), member)},
		{"boundary", "expired", append(before(eventRows(bson.M{"status": "A", "ticketing": true, "endAtIso": "2026-01-01T00:00:00Z"})), member)},
		{"no end", "event_unavailable", append(before(eventRows(bson.M{"status": "A", "ticketing": true})), member)},
		{"save", "", scan(fail)}, {"reread", "", scan(race, fail)}, {"removed", "revoked", scan(race, none)}, {"revoked", "revoked", scan(race, active)},
		{"concurrent", "already_used", scan(race, eventRows(used), ok)}, {"valid", "valid", scan(eventValue(used), ok)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			r, err := CheckIn(ctx, db.DB, code, actor, now)
			if (err != nil) != (tc.reason == "") || r.Reason != tc.reason || len(db.Commands) != len(tc.steps) {
				t.Fatal(r, err, len(db.Commands))
			}
			if r.Reason == "valid" || r.Reason == "already_used" {
				if r.TicketID() != "t" || r.Role != "Member" || db.Commands[len(db.Commands)-1].Lookup("updates", "0", "u", "$set", "checkedInTicketId").StringValue() != "t" {
					t.Fatal(r)
				}
			}
			if tc.name == "valid" {
				filter := db.Commands[5].Lookup("query").Document()
				if filter.Lookup("code").StringValue() != "TKT-12345678-abcd-4000-8000-012345678901" || filter.Lookup("usedAtIso", "$in", "0").Type != bson.TypeNull {
					t.Fatal(filter)
				}
			}
		})
	}
}
