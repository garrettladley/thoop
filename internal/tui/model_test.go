package tui

import (
	"context"
	"fmt"
	"log/slog"
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/garrettladley/thoop/internal/cache"
	"github.com/garrettladley/thoop/internal/client/whoop"
	"github.com/garrettladley/thoop/internal/storage"
	"github.com/garrettladley/thoop/internal/tui/page"
	"github.com/garrettladley/thoop/internal/tui/page/dashboard"
	"github.com/garrettladley/thoop/internal/tui/page/onboarding"
	"github.com/garrettladley/thoop/internal/tui/page/splash"
)

// fakeCache serves one cycle per day, whose ID is the day of the year.
type fakeCache struct {
	cache.CacheService
	historical cache.HistoricalData
	calendar   cache.CalendarData
}

func (*fakeCache) GetCycleForDate(_ context.Context, date time.Time) (*cache.CacheResult[*whoop.Cycle], error) {
	return &cache.CacheResult[*whoop.Cycle]{Data: scoredCycle(date)}, nil
}

func (*fakeCache) GetSleepForCycle(_ context.Context, id int64) (*cache.CacheResult[*whoop.Sleep], error) {
	return &cache.CacheResult[*whoop.Sleep]{Data: &whoop.Sleep{
		CycleID: id,
		Score:   &whoop.SleepScore{SleepPerformancePercentage: 80},
	}}, nil
}

func (*fakeCache) GetRecoveryForCycle(_ context.Context, id int64) (*cache.CacheResult[*whoop.Recovery], error) {
	return &cache.CacheResult[*whoop.Recovery]{Data: &whoop.Recovery{
		CycleID: id,
		Score:   &whoop.RecoveryScore{RecoveryScore: 50},
	}}, nil
}

func (*fakeCache) GetWorkoutsForDateRange(context.Context, time.Time, time.Time) (*cache.CacheResult[[]whoop.Workout], error) {
	return &cache.CacheResult[[]whoop.Workout]{Data: []whoop.Workout{{ID: "workout"}}}, nil
}

func (f *fakeCache) GetHistoricalData(context.Context, time.Time, int) (*cache.HistoricalData, error) {
	return &f.historical, nil
}

func (f *fakeCache) GetCalendarData(context.Context, time.Time) (*cache.CalendarData, error) {
	return &f.calendar, nil
}

func scoredCycle(date time.Time) *whoop.Cycle {
	return &whoop.Cycle{ID: int64(date.YearDay()), Start: date, Score: &whoop.CycleScore{Strain: 10}}
}

func newTestModel(t *testing.T, svc *fakeCache) *Model {
	t.Helper()

	m := New(Deps{
		Ctx:              t.Context(),
		Cancel:           func() {},
		Logger:           slog.New(slog.DiscardHandler),
		CacheService:     svc,
		NotificationChan: make(chan storage.Notification),
	})
	m.sseOnce.Do(func() {}) // no server to connect to
	m.page = page.Dashboard
	m.state.authChecked = true
	m.state.dashboard.AuthIndicator.Authenticated = true
	return &m
}

func press(m *Model, key string) tea.Cmd {
	msg := tea.KeyPressMsg{Text: key}
	switch key {
	case "enter":
		msg = tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		msg = tea.KeyPressMsg{Code: tea.KeyEscape}
	}
	_, cmd := m.Update(msg)
	return cmd
}

// flatten expands a possibly batched cmd without running its members.
func flatten(cmd tea.Cmd) []tea.Cmd {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		return batch
	}
	return []tea.Cmd{func() tea.Msg { return msg }}
}

// drain runs cmd and everything that follows from it.
func drain(m *Model, cmd tea.Cmd) {
	for _, c := range flatten(cmd) {
		_, next := m.Update(c())
		drain(m, next)
	}
}

func TestStaleFetchIgnoredAfterDateChange(t *testing.T) {
	t.Parallel()

	m := newTestModel(t, &fakeCache{})
	stale := press(m, "[")
	current := press(m, "[")
	want := int64(m.state.dashboard.EffectiveDate().YearDay())

	drain(m, current)
	drain(m, stale)

	if got := m.state.dashboard.CurrentCycle.ID; got != want {
		t.Errorf("current cycle = %d, want %d", got, want)
	}
	if got := m.state.dashboard.CurrentSleep.CycleID; got != want {
		t.Errorf("current sleep's cycle = %d, want %d", got, want)
	}
}

func TestNotificationRefreshesViewedDate(t *testing.T) {
	t.Parallel()

	m := newTestModel(t, &fakeCache{})
	drain(m, press(m, "["))
	want := int64(m.state.dashboard.EffectiveDate().YearDay())

	_, cmd := m.Update(NotificationMsg{})
	drain(m, flatten(cmd)[0]) // the other cmd listens for the next notification

	if got := m.state.dashboard.CurrentCycle.ID; got != want {
		t.Errorf("current cycle = %d, want %d", got, want)
	}
}

func TestNewCycleClearsPreviousData(t *testing.T) {
	t.Parallel()

	m := newTestModel(t, &fakeCache{})
	_, cmd := m.Update(dashboard.CycleMsg{Cycle: &whoop.Cycle{ID: 1000, Score: &whoop.CycleScore{Strain: 10}}})
	drain(m, cmd)

	// next morning, nothing in the new cycle is available yet
	m.Update(dashboard.CycleMsg{Cycle: &whoop.Cycle{ID: 1001}})
	m.Update(dashboard.SleepMsg{Err: context.DeadlineExceeded})
	m.Update(dashboard.RecoveryMsg{Err: context.DeadlineExceeded})
	m.Update(dashboard.WorkoutsMsg{Err: context.DeadlineExceeded})

	s := m.state.dashboard
	if s.CurrentSleep != nil || s.SleepScore != nil || s.CurrentRecovery != nil || s.RecoveryScore != nil ||
		s.StrainScore != nil || s.TodaysWorkouts != nil {
		t.Errorf("previous cycle's data still shown: %+v", s)
	}
}

func TestUnscoredUpdateClearsScores(t *testing.T) {
	t.Parallel()

	m := newTestModel(t, &fakeCache{})
	_, cmd := m.Update(dashboard.CycleMsg{Cycle: scoredCycle(time.Now())})
	drain(m, cmd)

	id := m.state.dashboard.CycleID
	m.Update(dashboard.SleepMsg{Sleep: &whoop.Sleep{CycleID: id, ScoreState: whoop.ScoreStatePendingScore}})
	m.Update(dashboard.RecoveryMsg{Recovery: &whoop.Recovery{CycleID: id, ScoreState: whoop.ScoreStatePendingScore}})

	if s := m.state.dashboard; s.SleepScore != nil || s.RecoveryScore != nil {
		t.Errorf("scores = %v, %v, want both nil", s.SleepScore, s.RecoveryScore)
	}
}

func TestReauthenticationRefreshesViewedDate(t *testing.T) {
	t.Parallel()

	m := newTestModel(t, &fakeCache{})
	drain(m, press(m, "["))
	want := int64(m.state.dashboard.EffectiveDate().YearDay())

	_, cmd := m.Update(onboarding.AuthFlowResultMsg{})
	for _, c := range flatten(cmd)[:2] { // the last cmd starts the token check timer
		drain(m, c)
	}

	if got := m.state.dashboard.CurrentCycle.ID; got != want {
		t.Errorf("current cycle = %d, want %d", got, want)
	}
}

func TestHistoricalData(t *testing.T) {
	t.Parallel()

	now := time.Now()
	var msg dashboard.HistoricalDataMsg
	for age := range 50 {
		created := now.AddDate(0, 0, -age)
		id := int64(1000 - age)
		hrv := 50.0
		if age > 30 {
			hrv = 100
		}
		// recoveries may not arrive newest first
		msg.Recoveries = append([]whoop.Recovery{{
			CycleID: id, CreatedAt: created, Score: &whoop.RecoveryScore{HRVRmssdMilli: hrv},
		}}, msg.Recoveries...)
		msg.Cycles = append(msg.Cycles, whoop.Cycle{ID: id, Start: created})
		msg.Sleeps = append(msg.Sleeps,
			whoop.Sleep{ID: "nap", CycleID: id, CreatedAt: created, Nap: true},
			whoop.Sleep{ID: "sleep", CycleID: id, CreatedAt: created},
		)
	}

	m := newTestModel(t, &fakeCache{})
	m.Update(msg)
	s := m.state.dashboard

	if got := len(s.HistoricalRecoveries); got != 7 {
		t.Fatalf("got %d recoveries, want 7", got)
	}
	for i, r := range s.HistoricalRecoveries {
		if want := int64(1000 - i); r.CycleID != want {
			t.Errorf("recovery %d is for cycle %d, want %d", i, r.CycleID, want)
		}
	}
	if got := len(s.HistoricalSleeps); got != 7 {
		t.Fatalf("got %d sleeps, want 7", got)
	}
	for i, sl := range s.HistoricalSleeps {
		if want := int64(1000 - i); sl.Nap || sl.CycleID != want {
			t.Errorf("sleep %d is %q for cycle %d, want main sleep for %d", i, sl.ID, sl.CycleID, want)
		}
	}
	if got := s.Averages.HRV; got != 50 {
		t.Errorf("30 day HRV average = %v, want 50", got)
	}
}

func TestCalendarDataSurvivesHistoricalData(t *testing.T) {
	t.Parallel()

	m := newTestModel(t, &fakeCache{})
	m.Update(dashboard.CalendarDataMsg{
		Recoveries: []whoop.Recovery{{CycleID: 1}, {CycleID: 2}},
		Cycles:     []whoop.Cycle{{ID: 1}, {ID: 2}},
	})
	m.Update(dashboard.HistoricalDataMsg{
		Recoveries: []whoop.Recovery{{CycleID: 2, Score: &whoop.RecoveryScore{}}},
		Cycles:     []whoop.Cycle{{ID: 2}},
	})
	press(m, "[")

	scored := make(map[int64]bool)
	for _, r := range m.state.dashboard.CalendarRecoveries {
		scored[r.CycleID] = r.Score != nil
	}
	if len(scored) != 2 || scored[1] || !scored[2] {
		t.Errorf("scored recoveries = %v, want 1 unscored and 2 scored", scored)
	}

	// a refetched month replaces the records already held
	m.Update(dashboard.CalendarDataMsg{Recoveries: []whoop.Recovery{{CycleID: 1, Score: &whoop.RecoveryScore{}}}})
	for _, r := range m.state.dashboard.CalendarRecoveries {
		if r.Score == nil {
			t.Errorf("recovery for cycle %d still unscored after refetch", r.CycleID)
		}
	}
}

func TestCalendarLoading(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		time.Sleep(14 * 24 * time.Hour) // away from the ends of the month

		m := newTestModel(t, &fakeCache{})
		press(m, "c")

		first := flatten(press(m, "["))
		second := flatten(press(m, "["))

		// each month change fetches, but there is only ever one spinner loop
		if got := len(first) + len(second); got != 3 {
			t.Errorf("got %d commands from two month changes, want 2 fetches and 1 tick", got)
		}

		m.Update(first[0]())
		if !m.state.dashboard.CalendarLoading {
			t.Error("response for the previous month finished loading the current one")
		}
		m.Update(second[0]())
		if m.state.dashboard.CalendarLoading {
			t.Error("still loading after the current month's response")
		}

		// the loop ends with loading, and starts again with the next fetch
		_, cmd := m.Update(first[1]())
		if cmd != nil {
			t.Error("spinner still ticking after loading finished")
		}
		if got := len(flatten(press(m, "["))); got != 2 {
			t.Errorf("got %d commands from month change, want a fetch and a tick", got)
		}

		// reopening at the selected date must not wait for a month no longer shown
		press(m, "esc")
		press(m, "c")
		if m.state.dashboard.CalendarLoading {
			t.Error("reopened calendar is loading")
		}
	})
}

func TestSplashTickIgnoredAfterSplash(t *testing.T) {
	t.Parallel()

	m := newTestModel(t, &fakeCache{})
	if _, cmd := m.Update(splash.TickMsg{}); cmd != nil {
		t.Error("splash tick on the dashboard started a second token check loop")
	}
}

func TestAnyKeySkipsSplash(t *testing.T) {
	t.Parallel()

	for _, key := range []string{"enter", "esc", "l", "t", "x"} {
		t.Run(key, func(t *testing.T) {
			t.Parallel()

			m := newTestModel(t, &fakeCache{})
			m.page = page.Splash
			press(m, key)
			if m.page != page.Dashboard {
				t.Errorf("page = %v, want dashboard", m.page)
			}
		})
	}
}

func TestScrollResetWhenLeavingTab(t *testing.T) {
	t.Parallel()

	m := newTestModel(t, &fakeCache{})
	m.state.dashboard.ActiveTab = dashboard.TabSleep
	m.state.dashboard.ScrollOffset = 20
	press(m, "esc")
	press(m, "enter")
	if s := m.state.dashboard; s.ActiveTab != dashboard.TabRecovery || s.ScrollOffset != 0 {
		t.Errorf("tab = %v at offset %d, want Recovery at 0", s.ActiveTab, s.ScrollOffset)
	}
}

func TestOverlayKeepsEscapesIntact(t *testing.T) {
	t.Parallel()

	m := newTestModel(t, &fakeCache{})
	base := "\x1b[31mtop\x1b[m\n\x1b[38;2;1;2;3mbottom row\x1b[m"
	overlay := "   \n  \x1b[32mhint\x1b[m"
	want := "\x1b[31mtop\x1b[m\n  \x1b[32mhint\x1b[m"
	if got := m.overlayStrings(base, overlay); got != want {
		t.Errorf("overlay = %q, want %q", got, want)
	}
}

func TestViewAtAnySize(t *testing.T) {
	t.Parallel()

	for _, p := range []page.ID{page.Splash, page.Onboarding, page.Dashboard} {
		for tab := dashboard.TabOverview; tab <= dashboard.TabStrain; tab++ {
			for _, size := range []int{0, 1, 2, 5, 20, 80} {
				t.Run(fmt.Sprintf("page %d/%s/%d", p, tab, size), func(t *testing.T) {
					t.Parallel()

					m := newTestModel(t, &fakeCache{})
					_, cmd := m.Update(dashboard.CycleMsg{Cycle: scoredCycle(time.Now())})
					drain(m, cmd)

					m.page = p
					m.state.dashboard.ActiveTab = tab
					m.Update(tea.WindowSizeMsg{Width: size, Height: size})
					m.View() // must not panic
				})
			}
		}
	}
}

func TestReplacedCycleResponsesIgnored(t *testing.T) {
	t.Parallel()

	m := newTestModel(t, &fakeCache{})
	now := time.Now()
	m.Update(dashboard.CycleMsg{Cycle: &whoop.Cycle{ID: 1, Start: now.Add(-24 * time.Hour)}})
	m.Update(dashboard.CycleMsg{Cycle: &whoop.Cycle{ID: 2, Start: now}})

	m.Update(dashboard.SleepMsg{Sleep: &whoop.Sleep{CycleID: 1}})
	m.Update(dashboard.RecoveryMsg{Recovery: &whoop.Recovery{CycleID: 1}})
	m.Update(dashboard.WorkoutsMsg{CycleStart: now.Add(-24 * time.Hour), Workouts: []whoop.Workout{{ID: "old"}}})

	d := m.state.dashboard
	if d.CurrentSleep != nil || d.CurrentRecovery != nil || d.TodaysWorkouts != nil {
		t.Errorf("previous cycle's data shown: %v, %v, %v", d.CurrentSleep, d.CurrentRecovery, d.TodaysWorkouts)
	}
}
