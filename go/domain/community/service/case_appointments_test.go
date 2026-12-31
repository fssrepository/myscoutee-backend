package service

import (
	"testing"
	"time"

	shared "github.com/fssrepository/myscoutee-backend/go/common/dto"
	"github.com/fssrepository/myscoutee-backend/go/domain/community/document"
	"github.com/fssrepository/myscoutee-backend/go/domain/community/dto"
	events "github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
	groups "github.com/fssrepository/myscoutee-backend/go/domain/groups/api"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

const (
	bookingDay = "2099-01-02"
	slotTime   = bookingDay + "T10:00:00Z"
	slotEnd    = bookingDay + "T11:00:00Z"
	bookingID  = "s:slot:a:" + slotTime
)

func bookingCase() bson.M {
	row := communityCase()
	row["support"] = bson.A{bson.M{"accountId": "other"}, bson.M{"accountId": "provider", "serviceId": "other"}, bson.M{"accountId": "provider", "serviceId": "s", "status": "accepted"}, bson.M{"accountId": "provider", "serviceId": "s", "status": "accepted"}}
	return row
}
func bookingService() bson.M {
	s := offerRow("s", "merchant")
	s["slotsEnabled"], s["staffAccountIds"], s["baseGroupId"] = true, bson.A{"provider"}, groups.BaseIDs[1]
	s["startAtIso"], s["endAtIso"], s["durationMinutes"] = slotTime, bookingDay+"T14:00:00Z", 60
	s["slotTemplates"] = bson.A{bson.M{"id": "a", "startAt": slotTime}, bson.M{"id": "b", "startAt": slotEnd}}
	return s
}
func bookingProfiles() bson.D {
	return communityRows(offerProfile("owner", 1), offerProfile("provider", 2), offerProfile("merchant", 3))
}
func booked() document.Appointment {
	return document.Appointment{ID: "booking", CustomerAccountID: "owner", ProviderAccountID: "provider", ServiceID: "s", CaseID: "case", SlotID: bookingID, SlotTemplateID: "a", StartAtISO: slotTime, EndAtISO: slotEnd, Status: "booked"}
}
func bookingCalendar(items ...document.Appointment) bson.M {
	return bson.M{"appointments": items, "version": int64(1)}
}

func TestAppointmentAccess(t *testing.T) {
	fail, none := testdb.Failure(), communityRows()
	for _, tc := range []struct {
		name     string
		status   int
		bookable bool
	}{
		{"missing", 404, false}, {"service error", 503, false}, {"service missing", 404, false}, {"inactive", 403, false}, {"group", 403, false}, {"link", 403, false},
		{"profiles", 503, false}, {"provider block", 403, false}, {"merchant block", 403, false}, {"calendar", 503, false}, {"pending", 200, false},
		{"in-progress", 200, true}, {"closed", 200, false}, {"draft", 200, false}, {"disabled", 200, false}, {"staff", 200, false}, {"accepted", 200, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row, s := bookingCase(), bookingService()
			viewer := offerProfile("owner", 1)
			switch tc.name {
			case "inactive":
				row["memberStates"] = bson.M{"owner": "invited"}
			case "group":
				s["baseGroupId"] = "other"
			case "link":
				delete(row, "support")
			case "provider block":
				viewer["blockedUserIds"] = bson.A{"p-provider"}
			case "merchant block":
				viewer["blockedUserIds"] = bson.A{"p-merchant"}
			case "pending":
				row["support"] = bson.A{bson.M{"accountId": "provider", "serviceId": "s", "status": "invited"}}
			case "in-progress":
				row["status"] = "in-progress"
			case "closed":
				row["status"] = "closed"
			case "draft":
				s["status"] = "draft"
			case "disabled":
				s["slotsEnabled"] = false
			case "staff":
				s["staffAccountIds"] = bson.A{}
			}
			steps := []bson.D{communityRows(row), communityRows(s), communityRows(viewer, offerProfile("provider", 2), offerProfile("merchant", 3)), none}
			switch tc.name {
			case "missing":
				steps[0] = none
			case "service error":
				steps[1] = fail
			case "service missing":
				steps[1] = none
			case "profiles":
				steps[2] = fail
			case "calendar":
				steps[3] = fail
			}
			c, status := appointmentAccess(t.Context(), testdb.Offline(t, steps...).DB, "owner", "case", "s", "provider")
			if status != tc.status || status == 200 && c.bookable != tc.bookable {
				t.Fatal(status, c)
			}
		})
	}
}

func TestServiceOccurrences(t *testing.T) {
	from := time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC)
	to := from.Add(72 * time.Hour)
	c := appointmentContext{service: &dto.ServiceOffering{}, serviceID: "s"}
	for _, bounds := range [][2]*string{{nil, nil}, {new(slotTime), nil}, {new("bad"), new(slotTime)}, {new(slotTime), new("bad")}} {
		c.service.StartAtISO, c.service.EndAtISO = bounds[0], bounds[1]
		if rows := c.occurrences(from, to); rows != nil {
			t.Fatal(rows)
		}
	}
	c.service = &dto.ServiceOffering{StartAtISO: new(slotTime), EndAtISO: new("2099-01-03T11:30:00Z"), DurationMinutes: 60, Frequency: "Daily",
		SlotTemplates: []shared.EventSlotTemplate{
			{}, {ID: new("bad")}, {ID: new("bad"), StartAt: new("not a date"), OverrideDate: new("")}, {Closed: new(true)},
			{ID: new("b"), StartAt: new(slotTime), Closed: new(false)}, {ID: new("a"), StartAt: new(slotTime)},
			{ID: new("extra"), StartAt: new(slotEnd), OverrideDate: new(bookingDay)},
			{ID: new("late"), StartAt: new(slotEnd)},
		}}
	rows := c.occurrences(from, to)
	if len(rows) != 3 || rows[0].template != "extra" || rows[1].template != "a" || rows[2].template != "b" {
		t.Fatal(rows)
	}
	for _, r := range [][2]string{{"bad", "bad"}, {bookingDay, "bad"}, {bookingDay, "2098-12-01"}, {bookingDay, "2099-12-01"}} {
		if _, _, ok := appointmentRange(&r[0], &r[1], from); ok {
			t.Fatal(r)
		}
	}
}

func TestAppointmentSlots(t *testing.T) {
	none := communityRows()
	q := AppointmentQuery{Provider: "provider", ServiceID: "s", Start: new(bookingDay), End: new(bookingDay), Limit: 1}
	if _, s := AppointmentSlots(t.Context(), testdb.Offline(t, none).DB, "owner", "case", q); s != 404 {
		t.Fatal(s)
	}
	for _, name := range []string{"range", "cursor", "basket", "disabled", "open", "price", "mine", "taken"} {
		t.Run(name, func(t *testing.T) {
			query := q
			s := bookingService()
			existing := booked()
			existing.ID, existing.AlternateID = "", "legacy"
			other, past, invalid, cancelled := booked(), booked(), booked(), booked()
			other.CustomerAccountID = "other"
			past.StartAtISO = taskStart
			invalid.StartAtISO = "bad"
			cancelled.Status = "cancelled"
			cal := communityRows(bookingCalendar(existing, invalid, past, cancelled, other))
			expected := 200
			switch name {
			case "range":
				query.Start = new("invalid")
				expected = 400
			case "cursor":
				query.Cursor = "-1"
				expected = 400
			case "basket":
				query.View = "basket"
				query.Start, query.End = nil, nil
			case "disabled":
				s["slotsEnabled"] = false
			case "open":
				cal = none
			case "price":
				s["pricing"] = bson.M{"currency": "EUR"}
				cal = none
			case "taken":
				cal = communityRows(bookingCalendar(other))
			}
			db := testdb.Offline(t, communityRows(bookingCase()), communityRows(s), bookingProfiles(), cal)
			got, status := AppointmentSlots(t.Context(), db.DB, "owner", "case", query)
			if status != expected {
				t.Fatal(status)
			}
			if status != 200 {
				return
			}
			result := got["result"].(bson.M)
			slots := result["slots"].([]events.CheckoutSlot)
			if len(slots) != 1 || slots[0].ID != bookingID {
				t.Fatal(result)
			}
			if name == "basket" || name == "disabled" {
				if result["total"] != 1 || result["nextCursor"] != nil || got["appointments"].([]document.Appointment)[0].ID != "legacy" {
					t.Fatal(got)
				}
			} else if result["total"] != 2 || result["nextCursor"] != "1" {
				t.Fatal(result)
			}
			if name == "price" && *result["currency"].(*string) != "EUR" || name == "open" && slots[0].AvailableSlots != 1 || name == "mine" && !slots[0].BookedByViewer || name == "taken" && slots[0].BookedByViewer {
				t.Fatal(result)
			}
		})
	}
}
