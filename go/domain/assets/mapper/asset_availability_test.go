package mapper

import (
	"github.com/fssrepository/myscoutee-backend/go/domain/assets/dto"
	"go.mongodb.org/mongo-driver/v2/bson"
	"slices"
	"testing"
	"time"
)

func bookingRow(status, start, end string, n int) bson.M {
	return bson.M{"_id": status, "assetCapacity": 8, "status": status, "booking": bson.M{"startAtIso": start, "endAtIso": end, "quantity": n}}
}
func TestOccupancyDayWindows(t *testing.T) {
	rows := []bson.M{bookingRow("accepted", "2026-03-01", "2026-03-04", 2), bookingRow("pending", "2026-03-03", "2026-03-05", 3), bookingRow("pending", "", "", 1)}
	now := time.Date(2026, 3, 7, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		order, cursor     string
		occupied, pending int
	}{{"all", "0", 2, 0}, {"all", "2", 2, 3}, {"all", "3", 0, 3}, {"earlier", "1", 0, 3}, {"earlier", "2", 2, 3}} {
		q := dto.AssetAvailabilityQuery{Order: tc.order, Cursor: tc.cursor, PageSize: new(1), RangeStart: "2026-03-01", RangeEnd: "2026-03-05"}
		got := OccupancyStatsPage("me", "a", rows, q, now)
		if got.Total != 5 || len(got.Items) != 1 || got.Items[0].Occupied != tc.occupied || got.Items[0].PendingQuantity != tc.pending || got.Items[0].Capacity != 8 {
			t.Fatal(tc, got)
		}
	}
}
func BenchmarkOccupancyStats(b *testing.B) {
	rows := make([]bson.M, 5000)
	date := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := range rows {
		start := date.AddDate(0, 0, i%365)
		rows[i] = bookingRow("accepted", start.Format(time.DateOnly), start.AddDate(0, 0, 2).Format(time.DateOnly), 1)
	}
	for _, cursor := range []string{"0", "300"} {
		b.Run(cursor, func(b *testing.B) {
			q := dto.AssetAvailabilityQuery{Cursor: cursor, RangeStart: "2026-01-01", RangeEnd: "2026-12-31"}
			for b.Loop() {
				if got := OccupancyStatsPage("me", "a", rows, q, date); len(got.Items) != 60 {
					b.Fatal(got.Total)
				}
			}
		})
	}
}

func TestOccupancySortingAndFilteredCapacity(t *testing.T) {
	now := dateOnly("2026-03-01")
	pending := bookingRow("pending", "2026-03-02T09:00", "2026-03-02T10:00", 3)
	pending["gender"] = "man"
	pending["note"] = "Awaiting owner confirmation."
	accepted := bookingRow("accepted", "2026-03-02T09:00:00Z", "2026-03-04", 2)
	oid := bson.NewObjectID()
	accepted["_id"] = oid
	manual := bookingRow("assigned", "2026-03-02T09:00", "", 4)
	manual["requestKind"] = "manual"
	b := manual["booking"].(bson.M)
	b["eventId"], b["subEventId"], b["slotLabel"] = "event", "sub", "Morning"
	rows := []bson.M{manual, accepted, pending, bookingRow("other", "2026-03-05", "", 1)}
	page := OccupancyPage(rows, dto.AssetAvailabilityQuery{}, now)
	if page.Total != 4 || len(page.Items) != 4 {
		t.Fatal(page)
	}
	p, a, m := page.Items[0], page.Items[1], page.Items[2]
	if p.Status != "pending" || p.Gender != "man" || p.Detail != nil || p.Remaining != 2 ||
		p.ScheduleLabel == nil || *p.ScheduleLabel != "Mar 2 9:00 AM - 10:00 AM" ||
		!slices.Equal(p.MenuActions, []string{"accept", "remove"}) {
		t.Fatal(p)
	}
	if a.ID != oid.Hex() || a.Remaining != 5 ||
		a.ScheduleLabel == nil || *a.ScheduleLabel != "Mar 2 9:00 AM - Mar 4 12:00 AM" ||
		!slices.Equal(a.MenuActions, []string{"makeManager"}) {
		t.Fatal(a)
	}
	if m.Status != "assigned" ||
		m.ScheduleLabel == nil || *m.ScheduleLabel != "Morning" ||
		!slices.Equal(m.MenuActions, []string{"manage"}) {
		t.Fatal(m)
	}
	accepted["requestKind"] = "borrow"
	accepted["booking"].(bson.M)["eventId"] = "event"
	accepted["booking"].(bson.M)["subEventId"] = "sub"
	for _, tc := range []struct {
		filter string
		total  int
	}{{"borrowed-items", 1}, {"pending-requests", 1}, {"active-items", 2}} {
		got := OccupancyPage(rows, dto.AssetAvailabilityQuery{Filter: tc.filter, DateISO: "2026-03-02"}, now)
		if got.Total != tc.total || len(got.Items) != tc.total || got.Items[0].Occupied != 3 || got.Items[0].PendingQuantity != 3 {
			t.Fatal(tc, got)
		}
		if tc.filter == "borrowed-items" && len(got.Items[0].MenuActions) != 0 {
			t.Fatal(got)
		}
	}
}

func TestOccupancyUndatedWindowsAndEarlierPage(t *testing.T) {
	rows := []bson.M{
		{"_id": "a", "requestedAtIso": "2026-03-04", "booking": bson.M{"eventId": "e"}},
		{"_id": "b", "booking": bson.M{"eventId": "e"}},
		{"_id": "c", "requestedAtIso": "2026-03-03"},
		{"_id": "future", "requestedAtIso": "2026-03-07"},
	}
	got := OccupancyPage(rows, dto.AssetAvailabilityQuery{Order: "earlier"}, dateOnly("2026-03-06"))
	if got.Total != 2 || len(got.Items) != 2 || got.Items[0].ID != "a" || got.Items[0].PendingCount != 2 || got.Items[1].PendingCount != 1 {
		t.Fatal(got)
	}
}

func TestOccupancyRanges(t *testing.T) {
	for _, tc := range []struct{ start, end, left, right string }{
		{"", "2026-03-01", "2026-03-01", "2026-03-02"},
		{"2026-03-01", "", "2026-03-01", "2026-03-02"},
		{"2026-03-01", "2026-03-01T10:00", "2026-03-01", "2026-03-02"},
		{"2026-03-03", "2026-03-01T00:00", "2026-03-01", "2026-03-03"},
	} {
		r := queryRange(dto.AssetAvailabilityQuery{RangeStart: tc.start, RangeEnd: tc.end})
		if r.start != dateOnly(tc.left) || r.end != dateOnly(tc.right) {
			t.Fatal(tc, r)
		}
	}
	for _, bad := range []string{"2026/03/01", "2026-03/01"} {
		if !dateTime(bad).IsZero() {
			t.Fatal(bad)
		}
	}
	now := dateOnly("2024-02-02")
	month := OccupancyStatsPage("me", "a", nil, dto.AssetAvailabilityQuery{Order: "later", Cursor: "-1", Page: new(1), PageSize: new(10)}, now)
	if month.Total != 29 || len(month.Items) != 10 || month.NextCursor == nil || *month.NextCursor != "20" || month.Items[0].DateISO != "2024-02-11" {
		t.Fatal(month)
	}
	reversed := OccupancyStatsPage("me", "a", nil, dto.AssetAvailabilityQuery{RangeStart: "2024-02-02", RangeEnd: "2024-02-01"}, now)
	if reversed.Total != 2 || len(reversed.Items) != 2 || reversed.Items[0].DateISO != "2024-02-01" {
		t.Fatal(reversed)
	}
}
