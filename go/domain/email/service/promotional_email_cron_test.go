package service

import (
	"testing"
	"time"
)

func TestSpringCampaignCalendar(t *testing.T) {
	start := time.Date(2025, 2, 1, 0, 0, 0, 0, time.UTC)
	for days, day := range map[string]int{"L * *": 28, "LW * *": 28, "1W * *": 3, "* * MON#2": 10, "* * 7": 2, "10 * MON": 10, "* * 5L": 28} {
		next := nextCronAfter("0 0 9 "+days, time.UTC, start)
		if !next.Equal(time.Date(2025, 2, day, 9, 0, 0, 0, time.UTC)) {
			t.Errorf("%s returned %v", days, next)
		}
	}
}

func TestCampaignCronBounds(t *testing.T) {
	start := time.Date(2025, 2, 1, 0, 0, 0, 0, time.UTC)
	for _, expr := range []string{"bad", "@every 1h", "0 0 0 * * MON#0", "0 0 0 * * MON#6", "0 0 0 L-99 * *", "0 0 0 31W FEB *", "0 0 0 31 FEB MON#2"} {
		if next := nextCronAfter(expr, time.UTC, start); !next.IsZero() {
			t.Fatal(expr, next)
		}
	}
	for clause, day := range map[string]int{"* * 5-7": 1, "L-1 * *": 27, "8W * *": 7, "9W * *": 10} {
		if next := nextCronAfter("0 0 8 "+clause, time.UTC, start); next.Day() != day || next.Month() != time.February {
			t.Fatal(clause, next)
		}
	}
	for _, field := range []string{"L-x", "L-0", "xxW", "0W", "31W"} {
		if got := campaignMonthDay(field, start, 28); got != 0 {
			t.Fatal(field, got)
		}
	}
	if day := campaignMonthDay("LW", time.Date(2025, 8, 1, 0, 0, 0, 0, time.UTC), 31); day != 29 {
		t.Fatal(day)
	}
}
