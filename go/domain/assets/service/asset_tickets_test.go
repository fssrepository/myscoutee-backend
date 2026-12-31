package service

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/assets/dto"
	events "github.com/fssrepository/myscoutee-backend/go/domain/events/service"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	notify "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/api"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestTicketSync(t *testing.T) {
	rows := []bson.M{{"type": "events", "id": "a", "revision": "current"}, {"type": "events", "id": "b", "revision": "r"}, {"type": "events", "id": "c"}}
	if got := SyncTickets(rows, dto.TicketSync{}); len(got["upserts"].([]bson.M)) != 3 {
		t.Fatal(got)
	}
	q := dto.TicketSync{Limit: new(1), LoadedTail: dto.TicketRevision{ID: "events:b"}, KnownItems: []dto.TicketRevision{{}, {ID: "gone"}, {ID: "events:b", Revision: "old"}, {ID: "events:b", Revision: "r"}, {ID: "events:a", Revision: "old"}}}
	got := SyncTickets(rows, q)
	updated := got["upserts"].([]bson.M)
	if got["total"] != 3 || !slices.Equal(got["removedIds"].([]string), []string{"gone"}) || len(updated) != 2 || updated[0]["id"] != "a" || updated[1]["id"] != "c" {
		t.Fatal(got)
	}
}

func TestQueryTickets(t *testing.T) {
	if got, n, err := QueryTickets(t.Context(), nil, "", "", 0, 10); err != nil || n != 0 || len(got) != 0 {
		t.Fatal(got, n, err)
	}
	profiles := assetRows(bson.M{"userId": "p"}, bson.M{})
	creds := assetRows(bson.M{"eventId": "a", "code": "a", "holderUserId": "p"}, bson.M{"eventId": "b", "code": "b", "holderUserId": "p"}, bson.M{"eventId": "c", "code": "c", "holderUserId": "u"})
	copies := assetRows(bson.M{"ownerUserId": "p", "sourceId": "a", "startAtIso": "2099-01-02T00:00:00Z"},
		bson.M{"ownerUserId": "p", "sourceId": "b", "startAtIso": "2099-01-01T00:00:00Z", "creatorUserId": "host", "workspaceGroupId": "g", "distanceKm": 1.234},
		bson.M{"ownerUserId": "u", "sourceId": "c", "endAtIso": "2000-01-01T00:00:00Z"})
	owner := assetRows(bson.M{"userId": "host", "name": "Owner", "images": bson.A{"avatar"}})
	group := assetRows(bson.M{"_id": "g", "name": "Group"})
	steps := []bson.D{profiles, creds, copies, owner, group}
	for i := range steps {
		trial := append(slices.Clone(steps[:i]), testdb.Failure())
		if _, _, err := QueryTickets(t.Context(), testdb.Offline(t, trial...).DB, "u", "upcoming", 0, 2); err == nil {
			t.Fatal(i)
		}
	}
	rows, total, err := QueryTickets(t.Context(), testdb.Offline(t, steps...).DB, "u", "upcoming", -1, 2)
	if err != nil || total != 2 || len(rows) != 2 || rows[0]["id"] != "b" || rows[0]["creatorAvatarUrl"] != "avatar" || rows[0]["workspaceGroupName"] != "Group" || rows[0]["distanceMetersExact"] != 1234 || rows[1]["creatorAvatarUrl"] != nil {
		t.Fatal(rows, total, err)
	}
	for _, page := range []int{0, 99} {
		got, n, err := QueryTickets(t.Context(), testdb.Offline(t, steps[:3]...).DB, "u", "Past", page, 0)
		if err != nil || n != 1 || page == 0 && (len(got) != 1 || got[0]["id"] != "c") || page > 0 && len(got) != 0 {
			t.Fatal(got, n, err)
		}
	}
	oid := bson.NewObjectID()
	got := ticket(events.Snapshot{Credential: bson.M{"_id": oid}}, bson.M{}, nil)
	if !strings.HasPrefix(got["revision"].(string), oid.Hex()) {
		t.Fatal(got)
	}
}

type assetDelivery struct {
	notify.NotificationDelivery
	sent []notify.NotificationIntent
	err  error
}

func (d *assetDelivery) Enqueue(_ context.Context, i notify.NotificationIntent) (*notify.Receipt, error) {
	d.sent = append(d.sent, i)
	return nil, d.err
}

func TestValidateTicket(t *testing.T) {
	const code = "TKT-12345678-0000-4000-8000-000000000000"
	user := bson.M{"userId": "admin"}
	w, empty, fail := testdb.Written(1), assetRows(), testdb.Failure()
	if _, err := ValidateTicket(t.Context(), testdb.Offline(t, fail).DB, user, code, nil); err == nil {
		t.Fatal("lookup failed")
	}
	if out, err := ValidateTicket(t.Context(), nil, user, "bad", nil); err != nil || out["reason"] != "invalid_code" || out["valid"] != false {
		t.Fatal(out, err)
	}
	ticket := func(used string) bson.M {
		return bson.M{"_id": "id", "eventId": "e", "holderUserId": "p", "status": "A", "code": code, "usedAtIso": used, "usedByUserId": "admin"}
	}
	event := assetRows(bson.M{"sourceId": "e", "creatorUserId": "admin", "status": "A", "ticketing": true, "endAtIso": "2099-01-01T00:00:00Z"})
	member := assetRows(bson.M{"role": "Manager"})
	holder := assetRows(bson.M{"name": "Holder", "images": bson.A{"avatar"}})
	scanned := ticket("2026-01-02T00:00:00Z")
	db := testdb.Offline(t, assetRows(ticket("")), event, empty, event, member, assetValue(scanned), w, holder)
	d := &assetDelivery{}
	out, err := ValidateTicket(t.Context(), db.DB, user, code, d)
	if err != nil || out["valid"] != true || out["ticket"].(bson.M)["holderAvatarUrl"] != "avatar" || len(d.sent) != 1 || d.sent[0].Type != "event-ticket-checked-in" {
		t.Fatal(out, err, d.sent)
	}
	for _, reply := range []bson.D{w, fail} {
		db = testdb.Offline(t, assetRows(scanned), event, empty, event, member, w, reply)
		d = &assetDelivery{err: errors.New("offline")}
		out, err = ValidateTicket(t.Context(), db.DB, user, code, d)
		if err != nil || out["valid"] != false || out["reason"] != "already_used" || len(d.sent) != 1 || d.sent[0].Type != "event-ticket-replay-warning" || d.sent[0].RecipientUserIDs[0] != "p" {
			t.Fatal(out, err, d.sent)
		}
	}
	for _, tc := range []struct {
		role  string
		reply bson.D
		want  string
	}{{"Admin", fail, "Member"}, {"Admin", empty, "Admin"}, {"Guest", holder, "Member"}, {"Manager", holder, "Manager"}} {
		got := ticketPayload(t.Context(), testdb.Offline(t, tc.reply).DB, events.CheckInResult{Ticket: scanned, Role: tc.role})
		if got["holderRole"] != tc.want {
			t.Fatal(tc, got)
		}
	}
}
