package cache

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/garrettladley/thoop/internal/client/whoop"
	"github.com/garrettladley/thoop/internal/repository"
	"github.com/garrettladley/thoop/internal/sqlite"
	"github.com/garrettladley/thoop/internal/xtime"
	"golang.org/x/oauth2"
)

// newCachedService returns a service backed by an empty cache and a fake API that
// serves the given records, keyed by path. Unknown paths return no records.
func newCachedService(t *testing.T, records map[string]any) (*Service, *repository.Repository) {
	t.Helper()

	db, err := sqlite.New(t.Context(), sqlite.DefaultConfig(filepath.Join(t.TempDir(), "test.db")))
	if err != nil {
		t.Fatalf("sqlite.New() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	repo := repository.New(db)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"records": records[r.URL.Path]})
	}))
	t.Cleanup(server.Close)

	tokenSource := oauth2.StaticTokenSource(&oauth2.Token{AccessToken: testAccessToken})
	client := whoop.New(tokenSource, whoop.WithProxyURL(server.URL), whoop.WithTimeout(time.Second))
	return NewService(client, repo), repo
}

func TestRangesDoNotTreatOneCachedRecordAsComplete(t *testing.T) {
	t.Parallel()

	start := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 0, 3)
	cycles := make([]whoop.Cycle, 0, 3)
	sleeps := make([]whoop.Sleep, 0, 3)
	workouts := make([]whoop.Workout, 0, 3)
	for i, id := range []string{"a", "b", "c"} {
		at := start.AddDate(0, 0, i).Add(time.Hour)
		cycleEnd := at.Add(time.Hour)
		cycles = append(cycles, whoop.Cycle{ID: int64(i), Start: at, End: &cycleEnd, ScoreState: whoop.ScoreStateUnscorable})
		sleeps = append(sleeps, whoop.Sleep{ID: id, Start: at, End: cycleEnd, ScoreState: whoop.ScoreStateUnscorable})
		workouts = append(workouts, whoop.Workout{ID: id, Start: at, End: cycleEnd, ScoreState: whoop.ScoreStateUnscorable})
	}
	svc, repo := newCachedService(t, map[string]any{
		"/v2/cycle":          cycles,
		"/v2/activity/sleep": sleeps,
		testWorkoutPath:      workouts,
	})

	if err := repo.Cycles.Upsert(t.Context(), &cycles[0]); err != nil {
		t.Fatalf("Cycles.Upsert() error = %v", err)
	}
	if err := repo.Sleeps.Upsert(t.Context(), &sleeps[0]); err != nil {
		t.Fatalf("Sleeps.Upsert() error = %v", err)
	}
	if err := repo.Workouts.Upsert(t.Context(), &workouts[0]); err != nil {
		t.Fatalf("Workouts.Upsert() error = %v", err)
	}

	gotCycles, err := svc.GetCyclesForRange(t.Context(), start, end)
	if err != nil {
		t.Fatalf("GetCyclesForRange() error = %v", err)
	}
	if len(gotCycles.Records) != 3 {
		t.Errorf("got %d cycles, want 3", len(gotCycles.Records))
	}
	gotSleeps, err := svc.GetSleepsForRange(t.Context(), start, end)
	if err != nil {
		t.Fatalf("GetSleepsForRange() error = %v", err)
	}
	if len(gotSleeps.Records) != 3 {
		t.Errorf("got %d sleeps, want 3", len(gotSleeps.Records))
	}
	gotWorkouts, err := svc.GetWorkoutsForDateRange(t.Context(), start, end)
	if err != nil {
		t.Fatalf("GetWorkoutsForDateRange() error = %v", err)
	}
	if len(gotWorkouts.Data) != 3 {
		t.Errorf("got %d workouts, want 3", len(gotWorkouts.Data))
	}

	// the cycles are now all cached, which is sufficient coverage
	gotCycles, err = svc.GetCyclesForRange(t.Context(), start, end)
	if err != nil {
		t.Fatalf("GetCyclesForRange() error = %v", err)
	}
	if !gotCycles.FromCache || len(gotCycles.Records) != 3 {
		t.Errorf("cached GetCyclesForRange() = %d records, FromCache %t", len(gotCycles.Records), gotCycles.FromCache)
	}
}

func TestGetCalendarDataRefreshesPendingRecovery(t *testing.T) {
	t.Parallel()

	start := time.Date(2024, 1, 1, 1, 0, 0, 0, time.UTC)
	cycle := whoop.Cycle{ID: 1, Start: start}
	scored := whoop.Recovery{CycleID: 1, ScoreState: whoop.ScoreStateScored, Score: &whoop.RecoveryScore{RecoveryScore: 80}}
	svc, repo := newCachedService(t, map[string]any{"/v2/recovery": []whoop.Recovery{scored}})
	svc.WithStalenessChecker(&AlwaysStaleChecker{})

	if err := repo.Cycles.Upsert(t.Context(), &cycle); err != nil {
		t.Fatalf("Cycles.Upsert() error = %v", err)
	}
	// cover the rest of the month so only the pending day can trigger a fetch
	for day := 2; day <= 31; day++ {
		id := int64(day)
		if err := repo.Cycles.Upsert(t.Context(), &whoop.Cycle{ID: id, Start: start.AddDate(0, 0, day-1)}); err != nil {
			t.Fatalf("Cycles.Upsert() error = %v", err)
		}
		if err := repo.Recoveries.Upsert(t.Context(), &whoop.Recovery{CycleID: id, ScoreState: whoop.ScoreStateScored}); err != nil {
			t.Fatalf("Recoveries.Upsert() error = %v", err)
		}
	}
	if err := repo.Recoveries.Upsert(t.Context(), &whoop.Recovery{CycleID: 1, ScoreState: whoop.ScoreStatePendingScore}); err != nil {
		t.Fatalf("Recoveries.Upsert() error = %v", err)
	}

	data, err := svc.GetCalendarData(t.Context(), start)
	if err != nil {
		t.Fatalf("GetCalendarData() error = %v", err)
	}
	for _, r := range data.Recoveries {
		if r.CycleID == 1 && r.Score == nil {
			t.Fatal("recovery is still pending, want the scored one from the API")
		}
	}
}

func TestLoadCalendarCacheKeysByRequestedTimezone(t *testing.T) {
	t.Parallel()

	svc, repo := newCachedService(t, nil)
	est := time.FixedZone("EST", -5*60*60)
	// the API reports UTC; this is 22:00 EST on Jan 10
	if err := repo.Cycles.Upsert(t.Context(), &whoop.Cycle{ID: 1, Start: time.Date(2024, 1, 11, 3, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatalf("Cycles.Upsert() error = %v", err)
	}
	if err := repo.Recoveries.Upsert(t.Context(), &whoop.Recovery{CycleID: 1, ScoreState: whoop.ScoreStateScored}); err != nil {
		t.Fatalf("Recoveries.Upsert() error = %v", err)
	}

	month := time.Date(2024, 1, 1, 0, 0, 0, 0, est)
	_, _, dates := svc.loadCalendarCache(t.Context(), month, month.AddDate(0, 1, 0))
	if len(dates) != 1 || !dates["2024-01-10"] {
		t.Fatalf("cached dates = %v, want only 2024-01-10", dates)
	}
}

func TestGetCalendarDataReportsFailureWithoutData(t *testing.T) {
	t.Parallel()

	svc, _ := newCachedService(t, nil)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if data, err := svc.GetCalendarData(ctx, time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)); err == nil {
		t.Fatalf("GetCalendarData() = %+v, want error", data)
	}
}

func TestMergePrefersNewerData(t *testing.T) {
	t.Parallel()

	recoveries := MergeRecoverySlices(
		[]whoop.Recovery{{CycleID: 1, ScoreState: whoop.ScoreStatePendingScore}},
		[]whoop.Recovery{{CycleID: 1, ScoreState: whoop.ScoreStateScored}},
	)
	if len(recoveries) != 1 || recoveries[0].ScoreState != whoop.ScoreStateScored {
		t.Errorf("MergeRecoverySlices() = %v, want the scored recovery", recoveries)
	}
	cycles := MergeCycleSlices(
		[]whoop.Cycle{{ID: 1, ScoreState: whoop.ScoreStatePendingScore}},
		[]whoop.Cycle{{ID: 1, ScoreState: whoop.ScoreStateScored}},
	)
	if len(cycles) != 1 || cycles[0].ScoreState != whoop.ScoreStateScored {
		t.Errorf("MergeCycleSlices() = %v, want the scored cycle", cycles)
	}
}

func TestShouldRefreshComparesDaysInOneTimezone(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		checker := NewDefaultStalenessChecker()
		now := time.Now()
		// the same instant falls on a different calendar day in at least one of these
		for _, offset := range []int{-12, 14} {
			dataDate := now.In(time.FixedZone("", offset*60*60))
			if !checker.ShouldRefresh(whoop.ScoreStateScored, dataDate, now.Add(-20*time.Minute)) {
				t.Errorf("data from now in UTC%+d treated as historical", offset)
			}
		}
	})
}

func TestCycleInProgressRefreshesLikeToday(t *testing.T) {
	t.Parallel()

	now := time.Now()
	cycle := whoop.Cycle{Start: now.AddDate(0, 0, -1), ScoreState: whoop.ScoreStateScored, FetchedAt: now.Add(-time.Hour)}
	svc := NewService(nil, nil)
	if !svc.shouldRefreshCycle(&cycle) {
		t.Error("cycle in progress treated as historical")
	}
	cycle.End = &now
	if svc.shouldRefreshCycle(&cycle) {
		t.Error("ended cycle from yesterday treated as current")
	}
}

const testAccessToken = "test"

const testWorkoutPath = "/v2/activity/workout"

func TestGetWorkoutsFallsBackToCache(t *testing.T) {
	t.Parallel()

	_, repo := newCachedService(t, nil)
	start := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := repo.Workouts.Upsert(t.Context(), &whoop.Workout{ID: "a", Start: start, End: start.Add(time.Hour), ScoreState: whoop.ScoreStateUnscorable}); err != nil {
		t.Fatalf("Upsert() error = %v", err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	t.Cleanup(server.Close)
	tokenSource := oauth2.StaticTokenSource(&oauth2.Token{AccessToken: testAccessToken})
	svc := NewService(whoop.New(tokenSource, whoop.WithProxyURL(server.URL)), repo)

	got, err := svc.GetWorkoutsForDateRange(t.Context(), start, start.AddDate(0, 0, 1))
	if err != nil || len(got.Data) != 1 || !got.FromCache {
		t.Errorf("GetWorkoutsForDateRange() = %v, %v, want the cached workout", got, err)
	}
}

// flakyAPI is a WHOOP API without any records that counts requests and can go offline.
type flakyAPI struct {
	requests atomic.Int64
	offline  atomic.Bool
	records  map[string]any
}

func (a *flakyAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.requests.Add(1)
	if a.offline.Load() {
		w.WriteHeader(http.StatusBadRequest) // not retried
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"records": a.records[r.URL.Path]})
}

func newFlakyService(t *testing.T, records map[string]any) (*Service, *repository.Repository, *flakyAPI) {
	t.Helper()

	_, repo := newCachedService(t, nil)
	api := &flakyAPI{records: records}
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	tokenSource := oauth2.StaticTokenSource(&oauth2.Token{AccessToken: testAccessToken})
	return NewService(whoop.New(tokenSource, whoop.WithProxyURL(server.URL)), repo), repo, api
}

// WHOOP last updated the data long ago, but it was only just fetched.
func TestFetchedDataIsServedFromCache(t *testing.T) {
	t.Parallel()

	const days = 50
	updated := time.Date(2024, 3, 1, 0, 0, 0, 0, time.UTC)
	reference := time.Date(2024, 2, 20, 12, 0, 0, 0, time.UTC)
	start := time.Date(2024, 2, 1, 1, 0, 0, 0, time.UTC)
	end := start.Add(23 * time.Hour)
	svc, _, api := newFlakyService(t, map[string]any{
		"/v2/cycle":          []whoop.Cycle{{ID: 1, Start: start, End: &end, UpdatedAt: updated, ScoreState: whoop.ScoreStateScored}},
		"/v2/recovery":       []whoop.Recovery{{CycleID: 1, UpdatedAt: updated, ScoreState: whoop.ScoreStateScored}},
		"/v2/activity/sleep": []whoop.Sleep{{ID: "s", Start: start, End: end, UpdatedAt: updated, ScoreState: whoop.ScoreStateScored}},
		testWorkoutPath:      []whoop.Workout{},
	})

	load := func() (*HistoricalData, *CacheResult[[]whoop.Workout]) {
		t.Helper()
		data, err := svc.GetHistoricalData(t.Context(), reference, days)
		if err != nil {
			t.Fatalf("GetHistoricalData() error = %v", err)
		}
		workouts, err := svc.GetWorkoutsForDateRange(t.Context(), start, end)
		if err != nil {
			t.Fatalf("GetWorkoutsForDateRange() error = %v", err)
		}
		return data, workouts
	}

	load()
	requests := api.requests.Load()
	api.offline.Store(true)

	data, workouts := load()
	if got := api.requests.Load(); got != requests {
		t.Errorf("made %d requests for data that was just fetched", got-requests)
	}
	if !data.FromCache || data.PartialCache || len(data.Cycles) != 1 || len(data.Recoveries) != 1 || len(data.Sleeps) != 1 {
		t.Errorf("cached historical data = %+v", data)
	}
	// that there were no workouts is known too
	if !workouts.FromCache || workouts.PartialCache {
		t.Errorf("cached workouts = %+v", workouts)
	}
}

// Many fresh records say nothing about the days that are missing.
func TestHistoricalDataRequiresEveryDay(t *testing.T) {
	t.Parallel()

	svc, repo, api := newFlakyService(t, nil)
	reference := time.Date(2024, 2, 20, 12, 0, 0, 0, time.UTC)
	for i := range 12 {
		start := reference.AddDate(0, 0, -i-1)
		cycle := whoop.Cycle{ID: int64(i), Start: start, End: new(start.AddDate(0, 0, 1)), ScoreState: whoop.ScoreStateScored}
		if err := repo.Cycles.Upsert(t.Context(), &cycle); err != nil {
			t.Fatalf("Upsert() error = %v", err)
		}
	}

	api.offline.Store(true)
	data, err := svc.GetHistoricalData(t.Context(), reference, 50)
	if err != nil {
		t.Fatalf("GetHistoricalData() error = %v", err)
	}
	if api.requests.Load() == 0 {
		t.Error("12 of 50 days accepted as complete")
	}
	if !data.PartialCache || len(data.Cycles) != 12 {
		t.Errorf("offline data = %d cycles, partial %t, want the 12 cached ones marked partial", len(data.Cycles), data.PartialCache)
	}
}

func TestGetCycleForDateUsesOverlappingCycle(t *testing.T) {
	t.Parallel()

	now := time.Now()
	svc, repo, api := newFlakyService(t, nil)
	api.offline.Store(true)

	// begun before midnight and still in progress
	current := whoop.Cycle{ID: 2, Start: xtime.StartOfDay(now).Add(-time.Hour), ScoreState: whoop.ScoreStateScored}
	if err := repo.Cycles.Upsert(t.Context(), &current); err != nil {
		t.Fatalf("Upsert() error = %v", err)
	}
	got, err := svc.GetCycleForDate(t.Context(), now)
	if err != nil || got.Data == nil || got.Data.ID != 2 || got.PartialCache || api.requests.Load() != 0 {
		t.Errorf("today's cycle = %+v, %v after %d requests, want the cached one", got, err, api.requests.Load())
	}

	// ended during the day, so a later cycle is missing
	day := time.Date(2024, 1, 10, 0, 0, 0, 0, time.UTC)
	earlier := whoop.Cycle{ID: 1, Start: day.Add(-time.Hour), End: new(day.Add(22 * time.Hour)), ScoreState: whoop.ScoreStateScored}
	if err := repo.Cycles.Upsert(t.Context(), &earlier); err != nil {
		t.Fatalf("Upsert() error = %v", err)
	}
	got, err = svc.GetCycleForDate(t.Context(), day)
	if err != nil || got.Data == nil || got.Data.ID != 1 || !got.PartialCache || api.requests.Load() == 0 {
		t.Errorf("cycle = %+v, %v after %d requests, want the cached one only as a fallback", got, err, api.requests.Load())
	}
}

func TestFetchedRangeReplacesCachedRecords(t *testing.T) {
	t.Parallel()

	svc, repo, _ := newFlakyService(t, nil)
	start := time.Date(2024, 1, 10, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 0, 1)
	for id, at := range map[string]time.Time{"deleted": start.Add(time.Hour), "overlapping": start.Add(-time.Minute)} {
		workout := whoop.Workout{ID: id, Start: at, End: at.Add(time.Hour), ScoreState: whoop.ScoreStateScored}
		if err := repo.Workouts.Upsert(t.Context(), &workout); err != nil {
			t.Fatalf("Upsert() error = %v", err)
		}
	}

	if _, err := svc.GetWorkoutsForDateRange(t.Context(), start, end); err != nil {
		t.Fatalf("GetWorkoutsForDateRange() error = %v", err)
	}

	if got, err := repo.Workouts.Get(t.Context(), "deleted"); err != nil || got != nil {
		t.Errorf("deleted workout = %v, %v, want it gone from the cache", got, err)
	}
	// it is not entirely within the range, so the fetch does not speak for it
	if got, err := repo.Workouts.Get(t.Context(), "overlapping"); err != nil || got == nil {
		t.Errorf("overlapping workout = %v, %v, want it kept", got, err)
	}
}
