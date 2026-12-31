package service

import (
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestSlotProjection(t *testing.T) {
	if !slotParentFull(bson.A{bson.M{"capacityTotal": 2, "acceptedMembers": 2}}) || slotParentFull(bson.A{bson.M{}}) {
		t.Fatal("capacity")
	}
	slot := bson.M{"acceptedMemberUserIds": bson.A{"a", "b"}, "pendingMemberUserIds": bson.A{"b", "c", "c"}, "subEventDefinitions": bson.A{bson.M{"optional": true, "capacityMax": 1}, bson.M{}, bson.M{"capacityMax": 8}, bson.M{"capacityMax": 4}, bson.M{"capacityMax": 9}}}
	occ := slotOccurrence(bson.M{"admins": bson.A{"a", "admin"}}, slot)
	if occ["acceptedMembers"] != int32(3) || occ["pendingMembers"] != int32(1) || occ["capacityTotal"] != int32(4) {
		t.Fatal(occ)
	}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	row := func(id, owner, title string, delta time.Duration) bson.M {
		return bson.M{"sourceId": id, "parentEventId": "p", "ownerUserId": owner, "creatorUserId": "c", "title": title, "updatedDate": now.Add(delta).Format(time.RFC3339), "startAtIso": now.Add(delta).Format(time.RFC3339), "endAtIso": "2026-01-02T00:00:00Z"}
	}
	rows := []bson.M{{}, {"sourceId": "other"}, {"sourceId": "old", "parentEventId": "p"}, {"sourceId": "t", "parentEventId": "p", "status": "T"},
		row("a", "", "initial", 0), row("a", "c", "canonical", 0), row("a", "c", "new", time.Hour), row("a", "c", "old", 0), row("a", "other", "copy", 2*time.Hour), row("b", "x", "first", 0)}
	slots := upcomingSlots(bson.M{"sourceId": "p"}, rows, now)
	if len(slots) != 2 || slots[0].(bson.M)["title"] != "first" || slots[1].(bson.M)["title"] != "new" {
		t.Fatal(slots)
	}
}

func TestRefreshSlotParents(t *testing.T) {
	ok, fail, none := testdb.Written(1), testdb.Failure(), eventRows()
	child := eventRows(bson.M{"sourceId": "c", "parentEventId": "p"})
	p := bson.M{"sourceId": "p", "slotsEnabled": true, "slotTemplates": bson.A{bson.M{}}}
	parents := eventRows(p, p)
	unchanged := eventRows(bson.M{}, bson.M{"generated": true}, bson.M{"slotsEnabled": true}, bson.M{"capacityTotal": 3}, bson.M{"capacityTotal": 2, "acceptedMembers": 2, "full": true})
	current := bson.M{"sourceId": "c", "parentEventId": "p", "capacityTotal": 3, "endAtIso": "2099-01-01T10:00:00Z"}
	cached := bson.M{"sourceId": "p", "slotsEnabled": true, "slotTemplates": p["slotTemplates"], "upcomingSlots": bson.A{slotOccurrence(p, current)}}
	existing := eventRows(bson.M{"upcomingSlots": bson.A{bson.M{}}})
	for _, tc := range []struct {
		name  string
		steps []bson.D
		fail  bool
	}{
		{"read", []bson.D{fail}, true}, {"unchanged", []bson.D{unchanged}, false}, {"parent", []bson.D{child, fail}, true},
		{"slots", []bson.D{child, parents, fail}, true}, {"clear", []bson.D{existing, ok}, false}, {"save", []bson.D{existing, fail}, true},
		{"already current", []bson.D{child, eventRows(cached), eventRows(current)}, false},
		{"last closed", []bson.D{child, parents, none, ok, ok}, false},
		{"open", []bson.D{child, parents, eventRows(bson.M{"sourceId": "c", "parentEventId": "p", "capacityTotal": 3, "endAtIso": "2099-01-01T10:00:00Z"}), ok, ok}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			if err := refreshEventSlots(t.Context(), db.DB, "c"); (err != nil) != tc.fail || len(db.Commands) != len(tc.steps) {
				t.Fatal(err, len(db.Commands))
			}
			if tc.name == "already current" {
				filter := db.Commands[2].Lookup("filter")
				if kind, _ := filter.Document().Lookup("eventType", "$ne").StringValueOK(); kind != "tournament-room" {
					t.Fatal("expected the occurrence query to exclude tournament rooms", filter)
				}
			}
			if len(tc.steps) == 5 && db.Commands[4].Lookup("updates", "0", "u", "$set", "full").Boolean() != (tc.name == "last closed") {
				t.Fatal(db.Commands[4])
			}
		})
	}
}

func TestCalendarRecurringSlots(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	user := bson.M{"userId": "u"}
	parent := bson.M{"sourceId": "e", "ownerUserId": "u", "creatorUserId": "u", "slotsEnabled": true, "title": "default", "startAtIso": "2027-01-01T08:00:00Z", "endAtIso": "2027-12-31T21:00:00Z", "frequency": "daily", "subEventsEnabled": true, "subEventDefinitions": bson.A{bson.M{"id": "s", "durationMinutes": 45}}, "slotTemplates": bson.A{bson.M{"id": "am", "startAt": "2027-01-01T09:00:00Z"}}}
	none, fail := eventRows(), testdb.Failure()
	main := eventRows(parent, bson.M{"sourceId": "plain", "ownerUserId": "u", "creatorUserId": "u"})
	stored := eventRows(bson.M{"sourceId": "room", "eventType": "tournament-room"}, bson.M{"sourceId": "e:slot:am:2027-01-01T09:00:00Z", "creatorUserId": "u", "title": "stored"})
	for _, steps := range [][]bson.D{{main, none, fail}, {main, none, stored, fail}, {eventRows(bson.M{"sourceId": "bad", "slotsEnabled": true, "slotTemplates": bson.A{"invalid"}}), none, none}} {
		db := testdb.Offline(t, steps...)
		if _, err := calendarItems(t.Context(), db.DB, user, now); err == nil || len(db.Commands) != len(steps) {
			t.Fatal(err, len(db.Commands))
		}
	}
	db := testdb.Offline(t, main, none, stored, none)
	records, err := calendarItems(t.Context(), db.DB, user, now)
	if err != nil || len(records) != 366 || records[1].Title != "stored" || records[365].Title != "default" {
		t.Fatal(err, len(records))
	}
}
