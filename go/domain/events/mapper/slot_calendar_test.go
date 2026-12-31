package mapper

import (
	"fmt"
	"slices"
	"testing"
	"time"

	shared "github.com/fssrepository/myscoutee-backend/go/common/dto"
	"github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
)

func slotQuery(t *testing.T, q dto.EventSubEventsQuery, now string) SlotQuery {
	t.Helper()
	s, ok := NewSlotQuery(q, slotDate(now))
	if !ok {
		t.Fatal(q)
	}
	return s
}

func dailySlots() dto.EventDetail {
	return dto.EventDetail{Title: "Workshop", StartAtISO: "2027-04-01T08:00", EndAtISO: "2027-04-30T21:00", Frequency: "daily", SlotsEnabled: true, SubEventsEnabled: true,
		SubEventDefinitions: []shared.SubEventDefinition{{ID: new("lesson"), DurationMinutes: new(int32(45))}},
		SlotTemplates:       []shared.EventSlotTemplate{{ID: new("morning"), StartAt: new("2027-04-01T09:00")}}}
}

// Mirror ActivityEventSubEventsMapperTest with fixed query times.
func TestCalendarCountsEveryOccurrenceBeforeCompaction(t *testing.T) {
	parent := dailySlots()
	parent.SlotTemplates = nil
	for h := 9; h < 19; h++ {
		parent.SlotTemplates = append(parent.SlotTemplates, shared.EventSlotTemplate{ID: new(fmt.Sprint(h)), StartAt: new(fmt.Sprintf("2027-04-01T%02d:00", h))})
	}
	q := dto.EventSubEventsQuery{View: "month", RangeStart: "2027-04-01", RangeEnd: "2027-04-30", CalendarCellLimit: new(int32(5)), PageSize: new(int32(1))}
	s := slotQuery(t, q, "2027-01-01")
	page := s.Page("event", &parent)
	if !s.Calendar || page.Total != 300 || len(page.Slots) != 300 || page.NextCursor != nil {
		t.Fatal(page.Total, len(page.Slots))
	}
	for _, slot := range page.Slots {
		if !s.Overlaps(slot) || len(slot.SubEventItems) != 1 || value(slot.SubEventItems[0].ID) != "lesson" {
			t.Fatal(slot)
		}
	}
	kept, cells := s.Compact(page.Slots)
	if len(kept) != 0 || len(cells) != 30 {
		t.Fatal(len(kept), len(cells))
	}
	for i, c := range cells {
		if c.Count != 10 || slotDate(c.StartAt).Day() != i+1 || slotDate(c.EndAt).Sub(slotDate(c.StartAt)) != 24*time.Hour {
			t.Fatal(c)
		}
	}
}

func TestCalendarCellKeepsSpanningSlotAndRespectsLocalMidnight(t *testing.T) {
	q := dto.EventSubEventsQuery{View: "week", RangeStart: "2027-04-01", RangeEnd: "2027-04-01", CalendarCellLimit: new(int32(1))}
	s := slotQuery(t, q, "2027-01-01")
	slots := []dto.EventSubEventsSlot{
		{ID: "long", StartAt: "2027-04-01T10:15", EndAt: "2027-04-01T11:30"},
		{ID: "instant", StartAt: "2027-04-01T10:30"},
		{ID: "earlier", StartAt: "2027-03-31T23:00", EndAt: "2027-04-01T00:00"},
		{ID: "next", StartAt: "2027-04-02T00:00"}, {ID: "invalid"},
	}
	for i, slot := range slots {
		if s.Overlaps(slot) != (i < 2) {
			t.Error(slot.ID)
		}
	}
	kept, cells := s.Compact(slots)
	if len(kept) != 1 || kept[0].ID != "long" || len(cells) != 1 || cells[0].Count != 2 || slotDate(cells[0].StartAt).Hour() != 10 {
		t.Fatal(kept, cells)
	}
	q.View, q.CalendarTimeZone = "month", "Europe/Bratislava"
	for _, tc := range []struct{ day, start, end string }{
		{"2026-10-25", "2026-10-24T22:00", "2026-10-25T23:00"},
		{"2026-03-29", "2026-03-28T23:00", "2026-03-29T22:00"},
	} {
		q.RangeStart, q.RangeEnd = tc.day, tc.day
		s = slotQuery(t, q, "2026-01-01")
		slot := dto.EventSubEventsSlot{ID: "first", StartAt: tc.start, EndAt: tc.end}
		last := dto.EventSubEventsSlot{ID: "last", StartAt: tc.end}
		if !s.Overlaps(slot) || s.Overlaps(last) {
			t.Fatal(tc.day)
		}
		kept, cells = s.Compact([]dto.EventSubEventsSlot{slot, {ID: "other", StartAt: tc.day + "T12:00"}, last})
		if len(kept) != 0 || len(cells) != 1 || cells[0].Count != 2 || !slotDate(cells[0].StartAt).Equal(slotDate(tc.start)) || !slotDate(cells[0].EndAt).Equal(slotDate(tc.end)) {
			t.Fatal(kept, cells)
		}
	}
}

func TestCalendarQueryBounds(t *testing.T) {
	for _, tc := range []struct {
		from, to, zone string
		limit          int32
		ok             bool
	}{
		{"", "2027-02-01", "", 1, false}, {"2027-01-01", "", "", 1, false}, {"2027-01-02", "2027-01-01", "", 1, false},
		{"2027-01-01", "2027-02-11", "UTC", 20, true}, {"2027-01-01", "2027-02-12", "", 1, false},
		{"2027-01-01", "2027-01-01", "Local", 1, false}, {"2027-01-01", "2027-01-01", "Missing/Zone", 1, false},
		{"2027-01-01", "2027-01-01", "", 0, false}, {"2027-01-01", "2027-01-01", "", 21, false},
	} {
		_, ok := NewSlotQuery(dto.EventSubEventsQuery{View: "week", RangeStart: tc.from, RangeEnd: tc.to, CalendarTimeZone: tc.zone, CalendarCellLimit: &tc.limit}, time.Time{})
		if ok != tc.ok {
			t.Error(tc)
		}
	}
}

func TestSlotPageMergesOverridesAndPaginatesInBothDirections(t *testing.T) {
	parent := dailySlots()
	parent.EndAtISO = "2027-04-05T21:00"
	parent.SlotTemplates = append(parent.SlotTemplates,
		shared.EventSlotTemplate{ID: new("evening"), StartAt: new("2027-04-01T18:00")},
		shared.EventSlotTemplate{ID: new("closed"), OverrideDate: new("2027-04-02"), Closed: new(true)},
		shared.EventSlotTemplate{ID: new("replacement"), OverrideDate: new("2027-04-03"), StartAt: new("2027-04-03T11:00"), SubEventDefinitions: []shared.SubEventDefinition{{DurationMinutes: new(int32(20))}}},
		shared.EventSlotTemplate{ID: new("broken")})
	for _, tc := range []struct {
		order  string
		page   int32
		cursor string
		starts []string
		total  int
		next   string
	}{
		{"", 0, "", []string{"01 09", "01 18"}, 7, "2"}, {"", 1, "", []string{"03 11", "04 09"}, 7, "4"},
		{"", 1, "6", []string{"05 18"}, 7, ""}, {"", 0, "10", nil, 7, ""},
		{"past", 0, "", []string{"05 18", "05 09"}, 7, "2"}, {"past", 0, "4", []string{"03 11", "01 18"}, 7, "6"},
	} {
		now := "2027-03-31"
		if tc.order == "past" {
			now = "2027-05-01"
		}
		s := slotQuery(t, dto.EventSubEventsQuery{PageSize: new(int32(2)), Page: tc.page, Cursor: tc.cursor, Order: tc.order}, now)
		page := s.Page("work", &parent)
		var starts []string
		for _, slot := range page.Slots {
			starts = append(starts, slotDate(slot.StartAt).Format("02 15"))
			if value(slot.SlotTemplateID) == "replacement" && slotDate(slot.EndAt).Minute() != 20 {
				t.Error(slot)
			}
			if SlotOwner(&slot) != slot.ID || slot.ParentEventID != "work" {
				t.Error(slot)
			}
		}
		if page.Total != tc.total || value(page.NextCursor) != tc.next || !slices.Equal(starts, tc.starts) {
			t.Error(tc, starts, page.Total, value(page.NextCursor))
		}
	}
	s := slotQuery(t, dto.EventSubEventsQuery{View: "month", RangeStart: "2027-04-02", RangeEnd: "2027-04-04", CalendarCellLimit: new(int32(5))}, "2027-01-01")
	if page := s.Page("work", &parent); page.Total != 3 || value(page.Slots[2].SlotTemplateID) != "replacement" {
		t.Fatal(page.Total)
	}
}

func TestOccurrenceCalendarAndPageAgree(t *testing.T) {
	for _, tc := range []struct {
		freq, anchor, from, until string
		dates                     []string
	}{
		{"monthly", "2028-01-31", "2028-01-01", "2028-03-31", []string{"2028-01-31", "2028-02-29", "2028-03-31"}},
		{"annual", "2028-02-29", "2028-01-01", "2030-03-01", []string{"2028-02-29", "2029-02-28", "2030-02-28"}},
		{"weekly", "2028-01-15", "2028-01-01", "2028-01-16", []string{"2028-01-01", "2028-01-08", "2028-01-15"}},
		{"bi-weekly", "2028-01-15", "2028-01-01", "2028-01-30", []string{"2028-01-15", "2028-01-29"}},
		{"daily", "2028-01-15", "2028-01-01T13:00", "2028-01-03", []string{"2028-01-02", "2028-01-03"}},
		{"custom", "2028-01-02", "2028-01-01", "2028-01-03", []string{"2028-01-02"}},
		{"one-time", "2028-01-02", "2028-01-03", "2028-01-04", nil},
		{"", "2028-01-02", "2028-01-01", "2028-01-02", []string{"2028-01-02"}},
	} {
		t.Run(tc.freq, func(t *testing.T) {
			p := dailySlots()
			p.Frequency, p.StartAtISO, p.EndAtISO = tc.freq, tc.from, tc.until+"T23:00"
			p.SlotTemplates[0].StartAt = new(tc.anchor + "T12:00")
			var dates, fromPage []string
			for _, d := range SlotOccurrenceStarts(tc.freq, slotDate(*p.SlotTemplates[0].StartAt), slotDate(p.StartAtISO), slotDate(p.EndAtISO)) {
				dates = append(dates, d.Format(time.DateOnly))
			}
			for _, slot := range slotQuery(t, dto.EventSubEventsQuery{}, "2026-01-01").Page("id", &p).Slots {
				fromPage = append(fromPage, slotDate(slot.StartAt).Format(time.DateOnly))
			}
			if !slices.Equal(tc.dates, dates) || !slices.Equal(tc.dates, fromPage) {
				t.Fatal(tc.dates, dates, fromPage)
			}
		})
	}
	if dates := SlotOccurrenceStarts("unknown", time.Time{}, time.Time{}, time.Time{}); len(dates) != 0 {
		t.Fatal(dates)
	}
}
