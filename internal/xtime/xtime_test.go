package xtime

import (
	"testing"
	"time"
)

func TestDaysAcrossDST(t *testing.T) {
	t.Parallel()

	tests := []struct {
		zone string
		day  time.Time // a day with a DST change
	}{
		{zone: "America/New_York", day: time.Date(2024, time.March, 10, 0, 0, 0, 0, time.UTC)},
		{zone: "America/New_York", day: time.Date(2024, time.November, 3, 0, 0, 0, 0, time.UTC)},
		{zone: "America/Santiago", day: time.Date(2026, time.September, 6, 0, 0, 0, 0, time.UTC)}, // skips midnight
	}
	for _, tt := range tests {
		loc, err := time.LoadLocation(tt.zone)
		if err != nil {
			t.Skipf("LoadLocation() error = %v", err)
		}
		year, month, day := tt.day.Date()
		noon := time.Date(year, month, day, 12, 0, 0, 0, loc)
		want := time.Date(year, month, day+1, 0, 0, 0, 0, loc)
		if got := StartOfNextDay(noon); !got.Equal(want) || got.Hour() != 0 {
			t.Errorf("StartOfNextDay(%v) = %v, want %v", noon, got, want)
		}
	}
}

func TestLastDayOfMonthWhenMidnightIsSkipped(t *testing.T) {
	t.Parallel()

	loc, err := time.LoadLocation("America/Asuncion")
	if err != nil {
		t.Skipf("LoadLocation() error = %v", err)
	}
	// midnight on Oct 1 2023 does not exist
	if got := LastDayOfMonth(time.Date(2023, time.September, 15, 0, 0, 0, 0, loc)).Day(); got != 30 {
		t.Errorf("LastDayOfMonth() = %d, want 30", got)
	}
}
