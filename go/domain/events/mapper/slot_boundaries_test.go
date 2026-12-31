package mapper

import (
	"errors"
	"testing"
	"time"

	shared "github.com/fssrepository/myscoutee-backend/go/common/dto"
	"github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestSlotCalendarPageMillisecondBoundary(t *testing.T) {
	parent := dailySlots()
	parent.SlotTemplates[0].StartAt = new("2027-04-01T09:00:00.000500Z")
	q := dto.EventSubEventsQuery{View: "week", RangeStart: "2027-04-01", RangeEnd: "2027-04-01"}
	now := "2027-04-01T09:45:00Z"
	for _, order := range []string{"past", "upcoming"} {
		q.Order = order
		q.CalendarCellLimit = nil
		list := slotQuery(t, q, now).Page("e", &parent)
		q.CalendarCellLimit = new(int32(2))
		calendar := slotQuery(t, q, now).Page("e", &parent)
		if list.Total != calendar.Total || (order == "past") != (list.Total == 1) {
			t.Errorf("%s list %d calendar %d", order, list.Total, calendar.Total)
		}
	}
}

func TestSnapshotWithoutViewer(t *testing.T) {
	c := MappingContext{Snapshots: map[string]bson.M{"e": {}}}
	row := bson.M{"sourceId": "e", "capacityTotal": 9, "eventType": "event", "locationCoordinates": bson.M{"longitude": 3.0}, "policies": bson.A{bson.M{}}, "slotTemplates": bson.A{bson.M{"subEventDefinitions": bson.A{bson.M{}}}}}
	event, err := c.Event(row)
	if err != nil || event.CurrentUserMembershipStatus != "none" || event.CapacityTotal != 9 {
		t.Fatal(event, err)
	}
	if d, err := EventDetail(row, false, "", false); err != nil || d.LocationCoordinates != nil || len(d.Policies) != 1 || len(d.SlotTemplates[0].SubEventDefinitions) != 1 {
		t.Fatal(d, err)
	}
	if sub, err := SubEventItem(bson.M{"groups": bson.A{bson.M{}}}); err != nil || len(sub.Groups) != 1 {
		t.Fatal(sub, err)
	}
}

func TestSlotOpenRanges(t *testing.T) {
	const day = "2027-04-02"
	start := slotDate(day)
	if len(SlotOccurrenceStarts("one-time", start, start.Add(-time.Hour), start.Add(-time.Minute))) != 0 {
		t.Fatal("future occurrence")
	}
	for _, q := range []dto.EventSubEventsQuery{{RangeStart: day}, {RangeEnd: day}} {
		s := slotQuery(t, q, "2027-01-01")
		if !s.matches(start, time.Time{}) || !s.matches(start, time.Unix(0, 0)) {
			t.Fatal(q)
		}
	}
	r := recurrenceFor("monthly", start)
	if r.index(start.Add(-time.Minute), false) != -1 || durationMinutes(r, 0, start, start) != 0 || durationMinutes(r, 0, start, start.Add(time.Hour)) != 60 {
		t.Fatal(r)
	}
	s := slotQuery(t, dto.EventSubEventsQuery{View: "week", CalendarCellLimit: new(int32(1)), RangeStart: "2027-03-28", RangeEnd: "2027-03-28", CalendarTimeZone: "Europe/Bratislava"}, "2027-01-01")
	if slots, cells := s.Compact(nil); len(slots) != 0 || len(cells) != 0 {
		t.Fatal(slots, cells)
	}
	parent := dailySlots()
	parent.SlotTemplates = nil
	if page := s.Page("e", &parent); page.Total != 0 {
		t.Fatal(page)
	}
	parent.Generated = true
	parent.SubEventDefinitions = nil
	parent.StartAtISO = "2027-03-28T07:00"
	parent.EndAtISO = "2027-03-28T09:00"
	if page := s.Page("e", &parent); page.Total != 1 || page.Slots[0].ID != "e:slot" {
		t.Fatal(page)
	}
	for _, start := range []string{"bad", "2027-03-28"} {
		slot := dto.EventSubEventsSlot{StartAt: start, EndAt: "bad", SlotSourceID: new("s")}
		populateSlot(&slot, &parent, nil)
		if value(slot.SubEventItems[0].SlotDurationMinutes) != 0 {
			t.Fatal(slot)
		}
	}
}
func TestSlotPlanOrderingAndOverrides(t *testing.T) {
	parent := dailySlots()
	parent.SlotTemplates = append(parent.SlotTemplates, shared.EventSlotTemplate{ID: new("afternoon"), StartAt: parent.SlotTemplates[0].StartAt})
	s := slotQuery(t, dto.EventSubEventsQuery{}, "2027-04-10T12:00")
	if page := s.Page("e", &parent); page.Total != 40 || value(page.Slots[0].SlotTemplateID) != "afternoon" {
		t.Fatal(page.Total)
	}
	past := slotQuery(t, dto.EventSubEventsQuery{Order: "past"}, "2027-04-10T12:00")
	if got := past.Page("e", &parent); got.Total != 20 {
		t.Fatal(got.Total)
	}
	if got := slotQuery(t, dto.EventSubEventsQuery{}, "2028-01-01").Page("e", &parent); got.Total != 0 {
		t.Fatal(got.Total)
	}
	parent.SlotTemplates = nil
	for _, at := range []string{"2027-03-30", "2027-04-30T20:59", "2027-04-01T12:00"} {
		parent.SlotTemplates = append(parent.SlotTemplates, shared.EventSlotTemplate{StartAt: &at, OverrideDate: &at})
	}
	if got := s.plans(&parent); len(got) != 0 {
		t.Fatal(got)
	}
	parent.EndAtISO = "2027-03-01"
	if s.plans(&parent) != nil {
		t.Fatal("negative span")
	}
}

func TestStageRecordProjection(t *testing.T) {
	items := []shared.SubEventItem{{ID: new("s"), RuntimeKind: new("stage"), EventID: new("event"), GroupsCount: new(int32(3))}}
	want := errors.New("cannot encode")
	if out, err := stageRecords(items, func(any) (bson.M, error) { return nil, want }); !errors.Is(err, want) || out != nil {
		t.Fatal(out, err)
	}
	out, err := StageRecords(items)
	if err != nil || len(out) != 1 {
		t.Fatal(out, err)
	}
	doc := out[0].(bson.M)
	if doc["id"] != "s" || doc["runtimeKind"] != nil || doc["eventId"] != nil || doc["groupsCount"] != nil {
		t.Fatal(doc)
	}
}

func TestCalendarExcludesPreEpochSlots(t *testing.T) {
	parent := dailySlots()
	parent.StartAtISO = "1969-12-01T08:00"
	parent.EndAtISO = "1969-12-02T18:00"
	parent.SlotTemplates[0].StartAt = new("1969-12-01T09:00")
	q := slotQuery(t, dto.EventSubEventsQuery{View: "week", RangeStart: "1969-12-01", RangeEnd: "1969-12-02", CalendarCellLimit: new(int32(2)), Order: "past"}, "2027-01-01")
	if page := q.Page("e", &parent); page.Total != 0 {
		t.Fatal(page)
	}
}

func TestSlotCalendarNextMillisecond(t *testing.T) {
	parent := dailySlots()
	parent.SlotTemplates[0].StartAt = new("2027-04-01T09:00:00.001Z")
	for _, limit := range []*int32{nil, new(int32(2))} {
		q := dto.EventSubEventsQuery{View: "week", RangeStart: "2027-04-01", RangeEnd: "2027-04-01", CalendarCellLimit: limit}
		if page := slotQuery(t, q, "2027-04-01T09:45:00.000500Z").Page("e", &parent); page.Total != 1 {
			t.Fatal(page)
		}
	}
}
