package calendar

import (
	"regexp"
	"strings"
	"testing"
	"time"
	_ "time/tzdata"

	"github.com/garrettladley/thoop/internal/client/whoop"
)

const dateLayout = "2006-01-02"

var ansiStyle = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func date2024(month time.Month, day, hour int) time.Time {
	return time.Date(2024, month, day, hour, 0, 0, 0, time.UTC)
}

func assertDates(t *testing.T, c Calendar, wantCursor string) {
	t.Helper()
	if got := c.Cursor().Format(dateLayout); got != wantCursor {
		t.Errorf("cursor = %s, want %s", got, wantCursor)
	}
	// the viewed month always follows the cursor
	if c.Month().Year() != c.Cursor().Year() || c.Month().Month() != c.Cursor().Month() {
		t.Errorf("month = %s, want the month of %s", c.Month().Format(dateLayout), wantCursor)
	}
}

func TestPrevMonth(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		cursor     time.Time
		wantCursor string
	}{
		{"same day exists", date2024(time.June, 15, 9), "2024-05-15"},
		{"clamps to leap february", date2024(time.March, 31, 9), "2024-02-29"},
		{"clamps to 30 day month", date2024(time.May, 31, 9), "2024-04-30"},
		{"crosses year", date2024(time.January, 31, 9), "2023-12-31"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := New(tt.cursor, date2024(time.December, 1, 9)).PrevMonth()
			assertDates(t, c, tt.wantCursor)
		})
	}
}

func TestNextMonth(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		cursor     time.Time
		today      time.Time
		wantCursor string
	}{
		{"same day exists", date2024(time.May, 15, 9), date2024(time.December, 1, 9), "2024-06-15"},
		{"does not skip february", date2024(time.January, 31, 9), date2024(time.December, 1, 9), "2024-02-29"},
		{"reaches short current month", date2024(time.January, 31, 9), date2024(time.February, 10, 9), "2024-02-10"},
		{"stops at current month", date2024(time.February, 10, 9), date2024(time.February, 10, 9), "2024-02-10"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := New(tt.cursor, tt.today).NextMonth()
			assertDates(t, c, tt.wantCursor)
		})
	}
}

func TestMoveCursor(t *testing.T) {
	t.Parallel()

	// the cursor keeps the time of day it was created with, which can be later
	// than the current time of day.
	c := New(date2024(time.June, 9, 23), date2024(time.June, 10, 9)).MoveCursor(1)
	assertDates(t, c, "2024-06-10")

	c = c.MoveCursor(1)
	assertDates(t, c, "2024-06-10")
}

func TestRender_PreviousMonthPadding(t *testing.T) {
	t.Parallel()

	// march 2024 starts on a friday, so it is preceded by february 25-29
	c := New(date2024(time.March, 31, 9), date2024(time.December, 1, 9))
	assertRow(t, c.Render(), "25 26 27 28 29 1 2")
}

func TestRender_MidnightSkippedByDST(t *testing.T) {
	t.Parallel()

	loc, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Fatalf("failed to load location: %v", err)
	}

	// clocks jump from 2024-09-08 00:00 to 01:00 in santiago
	today := time.Date(2024, time.September, 20, 9, 0, 0, 0, loc)
	c := New(time.Date(2024, time.September, 7, 9, 0, 0, 0, loc), today)
	assertRow(t, c.Render(), "1 2 3 4 5 6 [7]")
	assertRow(t, c.MoveCursor(1).Render(), "[8] 9 10 11 12 13 14")

	c = New(time.Date(2024, time.October, 8, 9, 0, 0, 0, loc), today.AddDate(0, 1, 0)).PrevMonth()
	assertDates(t, c, "2024-09-08")
}

func assertRow(t *testing.T, rendered, want string) {
	t.Helper()
	plain := ansiStyle.ReplaceAllString(rendered, "")
	for line := range strings.SplitSeq(plain, "\n") {
		if strings.Join(strings.Fields(strings.Trim(line, "│")), " ") == want {
			return
		}
	}
	t.Errorf("no calendar row %q in:\n%s", want, plain)
}

func TestBuildRecoveryDataUsesSelectionTimezone(t *testing.T) {
	t.Parallel()

	// 22:00 on Jan 1 in EST
	start := time.Date(2024, 1, 2, 3, 0, 0, 0, time.UTC)
	data := BuildRecoveryData(
		[]whoop.Recovery{{CycleID: 1, Score: &whoop.RecoveryScore{RecoveryScore: 70}}},
		[]whoop.Cycle{{ID: 1, Start: start}},
		time.FixedZone("EST", -5*60*60),
	)
	if data["2024-01-01"] != 70 || len(data) != 1 {
		t.Errorf("BuildRecoveryData() = %v, want the score on 2024-01-01", data)
	}
}
