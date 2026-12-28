package mapper

import (
	"github.com/fssrepository/myscoutee-backend/go/domain/assets/dto"
	"go.mongodb.org/mongo-driver/v2/bson"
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
