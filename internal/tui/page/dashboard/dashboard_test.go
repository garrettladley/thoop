package dashboard

import (
	"context"
	"image/color"
	"strings"
	"testing"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/garrettladley/thoop/internal/cache"
	"github.com/garrettladley/thoop/internal/client/whoop"
	"github.com/garrettladley/thoop/internal/tui/theme"
)

func TestHoursNeededIsReducedByNaps(t *testing.T) {
	t.Parallel()

	const hour = 60 * 60 * 1000
	if got := calculateHoursNeeded(8*hour, hour, hour, -2*hour); got != 8 {
		t.Errorf("hours needed = %v, want 8", got)
	}

	sleep := whoop.Sleep{Score: &whoop.SleepScore{
		StageSummary: whoop.SleepStages{TotalInBedTimeMilli: 8 * hour},
		SleepNeeded: whoop.SleepNeeded{
			BaselineMilli:             8 * hour,
			NeedFromSleepDebtMilli:    hour,
			NeedFromRecentStrainMilli: hour,
			NeedFromRecentNapMilli:    -2 * hour,
		},
	}}
	state := State{CurrentSleep: &sleep, HistoricalSleeps: []whoop.Sleep{sleep}}
	if got := calculateHoursVsNeededBaseline(state); got != 100 {
		t.Errorf("baseline = %v%%, want 100%%", got)
	}

	section := renderHoursVsNeededSection(state, 56)
	if !strings.Contains(section, "100%") {
		t.Errorf("section doesn't show 100%%:\n%s", section)
	}
	for _, c := range []color.Color{theme.ColorStrain, theme.ColorSleepDebt} {
		if segment := lipgloss.NewStyle().Foreground(c).Render(strings.Repeat("█", 5)); !strings.Contains(section, segment) {
			t.Errorf("section is missing the %v segment:\n%s", c, section)
		}
	}
	if !strings.Contains(section, "Recent Naps") || !strings.Contains(section, "-2:00") {
		t.Errorf("section doesn't explain the nap reduction:\n%s", section)
	}
	if got := lipgloss.Width(section); got != 56 {
		t.Errorf("section width = %d, want 56", got)
	}
}

func TestActivitiesTitle(t *testing.T) {
	t.Parallel()

	date := time.Date(2025, time.December, 22, 0, 0, 0, 0, time.UTC)
	if got, want := activitiesTitle(&date), "MON DEC 22 ACTIVITIES"; got != want {
		t.Errorf("title = %q, want %q", got, want)
	}
}

type workoutRangeCache struct {
	cache.CacheService
	end time.Time
}

func (c *workoutRangeCache) GetWorkoutsForDateRange(_ context.Context, _, end time.Time) (*cache.CacheResult[[]whoop.Workout], error) {
	c.end = end
	return nil, nil
}

func TestFetchWorkoutsEndsAtMidnightAcrossDST(t *testing.T) {
	t.Parallel()

	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	for _, day := range []time.Time{
		time.Date(2025, time.March, 9, 12, 0, 0, 0, loc),    // 23 hours long
		time.Date(2025, time.November, 2, 12, 0, 0, 0, loc), // 25 hours long
	} {
		var svc workoutRangeCache
		FetchWorkoutsForDateCmd(t.Context(), &svc, day, day)()
		if want := time.Date(2025, day.Month(), day.Day()+1, 0, 0, 0, 0, loc); !svc.end.Equal(want) {
			t.Errorf("range for %s ends %s, want %s", day.Format(time.DateOnly), svc.end, want)
		}
	}
}

func TestOverviewShowsCycleWithoutRecovery(t *testing.T) {
	t.Parallel()

	strain := 12.3
	state := State{CurrentCycle: &whoop.Cycle{}, StrainScore: &strain}
	state.SetPending()
	if view := renderOverview(state, 120, 40); strings.Contains(view, "12.3") {
		t.Errorf("strain shown while still loading:\n%s", view)
	}

	state.ClearPendingSleep()
	state.ClearPendingRecovery()
	if view := renderOverview(state, 120, 40); !strings.Contains(view, "12.3") {
		t.Errorf("strain not shown once loaded:\n%s", view)
	}
}
