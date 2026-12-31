package service

import (
	shared "github.com/fssrepository/myscoutee-backend/go/common/dto"
	"github.com/fssrepository/myscoutee-backend/go/domain/community/document"
	"github.com/fssrepository/myscoutee-backend/go/domain/community/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"strings"
	"testing"
	"time"
)

func TestCancelAppointment(t *testing.T) {
	for _, bad := range []bson.M{{"bad": make(chan string)}, {"title": 1}} {
		if _, s := appointmentChange(bad, "k"); s != 503 {
			t.Fatal(s)
		}
	}
	fail, none, ok := testdb.Failure(), communityRows(), testdb.Written(1)
	for _, tc := range []struct {
		name string
		want int
	}{
		{"case", 404}, {"load", 503}, {"id", 404}, {"other case", 404}, {"denied", 403}, {"cancelled", 200},
		{"conflict", 409}, {"write", 503}, {"owner", 200}, {"provider", 200}, {"customer", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := booked()
			a.CustomerAccountID = "customer"
			actor := "owner"
			switch tc.name {
			case "id":
				a.ID = "other"
			case "other case":
				a.CaseID = "other"
			case "denied":
				actor = "member"
			case "cancelled":
				a.Status = "cancelled"
			case "provider":
				actor = "member"
				a.ProviderAccountID = actor
			case "customer":
				actor = "member"
				a.CustomerAccountID = actor
			}
			steps := []bson.D{communityRows(communityCase()), communityRows(bookingCalendar(a)), ok}
			switch tc.name {
			case "case":
				steps[0] = none
			case "load":
				steps[1] = fail
			case "conflict":
				steps[2] = testdb.Written(0)
			case "write":
				steps[2] = fail
			}
			db := testdb.Offline(t, steps...)
			change, s := CancelAppointment(t.Context(), db.DB, actor, "case", a.ProviderAccountID, "booking")
			if s != tc.want {
				t.Fatal(s)
			}
			if s == 200 {
				if change.OccurrenceKey != "cancel:booking" {
					t.Fatal(change)
				}
				if tc.name == "cancelled" {
					if len(db.Commands) != 2 {
						t.Fatal("cancelled twice")
					}
				} else if db.Commands[2].Lookup("updates", "0", "u", "appointments", "0", "status").StringValue() != "cancelled" {
					t.Fatal(db.Commands)
				}
			}
		})
	}
}

func TestSelectAppointments(t *testing.T) {
	day := time.Date(2099, 1, 2, 0, 0, 0, 0, time.UTC)
	later := day.Add(18 * time.Hour)
	for _, tc := range []struct {
		name string
		want int
	}{
		{"unavailable", 409}, {"prefix", 400}, {"missing", 400}, {"invalid", 400}, {"unknown", 409}, {"past", 409}, {"overlap", 409}, {"occupied", 409},
		{"bad end", 503}, {"old", 200}, {"replacement", 200}, {"retained", 200}, {"adjacent", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := appointmentContext{actor: "owner", caseID: "case", provider: "provider", serviceID: "s", bookable: true, calendar: &document.Calendar{}, service: &dto.ServiceOffering{StartAtISO: new(slotTime), EndAtISO: new(bookingDay + "T13:00:00Z"), DurationMinutes: 60, SlotTemplates: []shared.EventSlotTemplate{
				{ID: new("a"), StartAt: new(slotTime)}, {ID: new("b"), StartAt: new(slotEnd)}, {ID: new("overlap"), StartAt: new(slotTime)},
			}}}
			now := day
			ids := []string{bookingID}
			a := booked()
			switch tc.name {
			case "unavailable":
				c.bookable = false
			case "prefix":
				ids[0] = "wrong"
			case "missing":
				ids[0] = "s:slot:a"
			case "invalid":
				ids[0] = "s:slot:a:2099-99-99T12:00:00Z"
			case "unknown":
				ids[0] = "s:slot:other:" + slotTime
			case "past":
				now = later
				o := c.occurrences(day, later)[0]
				if c.quoteSlot(o, now).AvailableSlots != 0 {
					t.Fatal("past slot available")
				}
			case "overlap":
				ids = append(ids, "s:slot:overlap:"+slotTime)
			case "occupied":
				a.CaseID = "other"
				c.calendar.Appointments = []document.Appointment{a}
			case "bad end":
				a.EndAtISO = "bad"
				c.calendar.Appointments = []document.Appointment{a}
			case "old":
				ids = nil
				invalid, past, cancelled, other := booked(), booked(), booked(), booked()
				invalid.StartAtISO = "bad"
				past.StartAtISO = taskStart
				cancelled.Status = "cancelled"
				other.ServiceID = "other"
				c.calendar.Appointments = []document.Appointment{invalid, past, cancelled, other}
			case "replacement":
				a.SlotID = "old"
				c.calendar.Appointments = []document.Appointment{a}
			case "retained":
				c.calendar.Appointments = []document.Appointment{a}
			case "adjacent":
				a.CustomerAccountID = "other"
				a.StartAtISO = slotEnd
				a.EndAtISO = bookingDay + "T12:00:00Z"
				c.calendar.Appointments = []document.Appointment{a}
			}
			if s := c.selectSlots(ids, now); s != tc.want {
				t.Fatal(s, c.calendar)
			}
			if tc.name == "replacement" && (c.calendar.Appointments[0].Status != "cancelled" || len(c.bookings()) != 1) {
				t.Fatal(c.calendar)
			}
			if tc.name == "retained" && (len(c.bookings()) != 1 || c.bookings()[0].ID != "booking") {
				t.Fatal(c.calendar)
			}
		})
	}
}

func TestSaveAppointments(t *testing.T) {
	for _, q := range []AppointmentSelection{{}, {OperationID: strings.Repeat("x", 101)}, {OperationID: "op"}, {OperationID: "op", SlotIDs: make([]*string, 51)}, {OperationID: "op", SlotIDs: []*string{nil}}} {
		if _, _, s := SaveAppointments(t.Context(), nil, "owner", "case", q); s != 400 {
			t.Fatal(s)
		}
	}
	for _, tc := range []struct {
		name string
		want int
	}{
		{"case", 404}, {"denied", 403}, {"audience", 200}, {"missing signature", 409}, {"wrong", 409}, {"replay", 200},
		{"missing version", 409}, {"stale", 409}, {"invalid", 400}, {"duplicate", 409}, {"insert error", 503}, {"created", 200}, {"update", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := AppointmentSelection{ServiceID: "s", ProviderAccountID: "provider", OperationID: "op", SlotIDs: []*string{new(bookingID), new(bookingID)}}
			row, cal := bookingCase(), bookingCalendar(booked())
			actor := "owner"
			if tc.name == "audience" || tc.name == "denied" {
				actor = "member"
				row["audienceAccountIds"] = bson.A{}
				if tc.name == "audience" {
					row["audienceAccountIds"] = bson.A{actor}
				}
			}
			steps := []bson.D{communityRows(row), communityRows(bookingService()), bookingProfiles(), communityRows(), testdb.Written(1)}
			switch tc.name {
			case "case":
				steps[0] = communityRows()
			case "missing signature", "wrong", "replay":
				cal["lastOperationId"] = "op"
				if tc.name == "wrong" {
					cal["lastOperationSignature"] = "wrong"
				}
				if tc.name == "replay" {
					cal["lastOperationSignature"] = "owner:case:s:" + bookingID
				}
				steps[3] = communityRows(cal)
			case "missing version", "stale", "update":
				steps[3] = communityRows(cal)
				if tc.name == "stale" {
					q.Version = new(int64(0))
				}
				if tc.name == "update" {
					q.Version = new(int64(1))
					cal["lastOperationId"] = "old"
				}
			case "invalid":
				q.SlotIDs[0] = new("bad")
			case "duplicate":
				steps[4] = testdb.DuplicateKey()
			case "insert error":
				steps[4] = testdb.Failure()
			}
			db := testdb.Offline(t, steps...)
			got, change, s := SaveAppointments(t.Context(), db.DB, actor, "case", q)
			if s != tc.want {
				t.Fatal(s, got, len(db.Commands))
			}
			if s == 200 {
				if change.OccurrenceKey != "op" || len(got["appointments"].([]document.Appointment)) != 1 {
					t.Fatal(got, change)
				}
				version := *got["version"].(*int64)
				if tc.name == "replay" && (len(db.Commands) != 4 || version != 1) || tc.name == "update" && version != 2 || tc.name == "created" && version != 0 {
					t.Fatal(version, len(db.Commands))
				}
			}
		})
	}
}
