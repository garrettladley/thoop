package repository

import (
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/garrettladley/thoop/internal/client/whoop"
	"github.com/garrettladley/thoop/internal/sqlite"
)

func newTestRepository(t *testing.T) *Repository {
	t.Helper()

	db, err := sqlite.New(t.Context(), sqlite.DefaultConfig(filepath.Join(t.TempDir(), "test.db")))
	if err != nil {
		t.Fatalf("sqlite.New() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return New(db)
}

func TestCycleGetByDateUsesCallerTimezone(t *testing.T) {
	t.Parallel()

	repo := newTestRepository(t)
	est := time.FixedZone("EST", -5*60*60)
	// 22:00 EST on Jan 1 is already Jan 2 in UTC
	start := time.Date(2024, 1, 2, 3, 0, 0, 0, time.UTC)
	if err := repo.Cycles.Upsert(t.Context(), &whoop.Cycle{ID: 1, Start: start, End: new(start.Add(time.Hour))}); err != nil {
		t.Fatalf("Upsert() error = %v", err)
	}

	got, err := repo.Cycles.GetByDate(t.Context(), time.Date(2024, 1, 1, 12, 0, 0, 0, est))
	if err != nil || got == nil {
		t.Fatalf("GetByDate(Jan 1) = %v, %v, want the cycle", got, err)
	}
	got, err = repo.Cycles.GetByDate(t.Context(), time.Date(2024, 1, 2, 12, 0, 0, 0, est))
	if err != nil || got != nil {
		t.Fatalf("GetByDate(Jan 2) = %v, %v, want none", got, err)
	}
}

func TestCycleGetByDateOnDSTChange(t *testing.T) {
	t.Parallel()

	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skipf("LoadLocation() error = %v", err)
	}
	repo := newTestRepository(t)
	// Mar 10 2024 is 23 hours long
	sameDay := time.Date(2024, 3, 10, 0, 15, 0, 0, loc)
	nextDay := time.Date(2024, 3, 11, 0, 30, 0, 0, loc)
	if err := repo.Cycles.UpsertBatch(t.Context(), []whoop.Cycle{{ID: 1, Start: sameDay}, {ID: 2, Start: nextDay}}); err != nil {
		t.Fatalf("UpsertBatch() error = %v", err)
	}

	got, err := repo.Cycles.GetByDate(t.Context(), sameDay)
	if err != nil || got == nil {
		t.Fatalf("GetByDate() = %v, %v", got, err)
	}
	if got.ID != 1 {
		t.Fatalf("GetByDate() ID = %d, want 1", got.ID)
	}
}

func TestGetByDateRangeUsesCallerTimezone(t *testing.T) {
	t.Parallel()

	repo := newTestRepository(t)
	est := time.FixedZone("EST", -5*60*60)
	start := time.Date(2024, 1, 2, 3, 0, 0, 0, time.UTC)
	if err := repo.Sleeps.Upsert(t.Context(), &whoop.Sleep{ID: "sleep", Start: start, End: start.Add(time.Hour)}); err != nil {
		t.Fatalf("Upsert() error = %v", err)
	}
	if err := repo.Workouts.Upsert(t.Context(), &whoop.Workout{ID: "workout", Start: start, End: start.Add(time.Hour)}); err != nil {
		t.Fatalf("Upsert() error = %v", err)
	}

	dayStart := time.Date(2024, 1, 1, 0, 0, 0, 0, est)
	dayEnd := dayStart.AddDate(0, 0, 1)
	sleeps, err := repo.Sleeps.GetByDateRange(t.Context(), dayStart, dayEnd, nil)
	if err != nil || len(sleeps.Records) != 1 {
		t.Errorf("Sleeps.GetByDateRange() = %v, %v, want 1 record", sleeps, err)
	}
	workouts, err := repo.Workouts.GetByDateRange(t.Context(), dayStart, dayEnd, nil)
	if err != nil || len(workouts.Records) != 1 {
		t.Errorf("Workouts.GetByDateRange() = %v, %v, want 1 record", workouts, err)
	}
}

func TestGetByDateRangeKeepsRecordsSharingStartAcrossPages(t *testing.T) {
	t.Parallel()

	repo := newTestRepository(t)
	base := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	for i, hour := range []int{1, 2, 2, 3} {
		start := base.Add(time.Duration(hour) * time.Hour)
		workout := whoop.Workout{ID: strconv.Itoa(i), Start: start, End: start.Add(time.Hour)}
		if err := repo.Workouts.Upsert(t.Context(), &workout); err != nil {
			t.Fatalf("Upsert() error = %v", err)
		}
	}

	seen := make(map[string]bool)
	params := &CursorParams{Limit: 2}
	for {
		page, err := repo.Workouts.GetByDateRange(t.Context(), base, base.AddDate(0, 0, 1), params)
		if err != nil {
			t.Fatalf("GetByDateRange() error = %v", err)
		}
		for _, w := range page.Records {
			seen[w.ID] = true
		}
		if page.NextCursor == nil {
			break
		}
		params.Cursor = page.NextCursor
	}
	if len(seen) != 4 {
		t.Fatalf("paged through %v, want all 4 workouts", seen)
	}
}

func TestRecoveryGetByCycleIDsKeepsRequestedOrder(t *testing.T) {
	t.Parallel()

	repo := newTestRepository(t)
	if err := repo.Recoveries.UpsertBatch(t.Context(), []whoop.Recovery{{CycleID: 1}, {CycleID: 2}, {CycleID: 3}}); err != nil {
		t.Fatalf("UpsertBatch() error = %v", err)
	}

	got, err := repo.Recoveries.GetByCycleIDs(t.Context(), []int64{3, 2, 1})
	if err != nil || len(got) != 3 {
		t.Fatalf("GetByCycleIDs() = %v, %v, want 3 recoveries", got, err)
	}
	if got[0].CycleID != 3 || got[2].CycleID != 1 {
		t.Fatalf("GetByCycleIDs() order = %d..%d, want 3..1", got[0].CycleID, got[2].CycleID)
	}
}

func TestGetByDateRangeExcludesEnd(t *testing.T) {
	t.Parallel()

	repo := newTestRepository(t)
	start := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 0, 1)
	if err := repo.Cycles.Upsert(t.Context(), &whoop.Cycle{ID: 1, Start: end}); err != nil {
		t.Fatalf("Upsert() error = %v", err)
	}
	if err := repo.Sleeps.Upsert(t.Context(), &whoop.Sleep{ID: "sleep", Start: end, End: end.Add(time.Hour)}); err != nil {
		t.Fatalf("Upsert() error = %v", err)
	}
	if err := repo.Workouts.Upsert(t.Context(), &whoop.Workout{ID: "workout", Start: end, End: end.Add(time.Hour)}); err != nil {
		t.Fatalf("Upsert() error = %v", err)
	}

	cycles, err := repo.Cycles.GetByDateRange(t.Context(), start, end, nil)
	if err != nil || len(cycles.Records) != 0 {
		t.Errorf("Cycles.GetByDateRange() = %v, %v, want none", cycles, err)
	}
	sleeps, err := repo.Sleeps.GetByDateRange(t.Context(), start, end, nil)
	if err != nil || len(sleeps.Records) != 0 {
		t.Errorf("Sleeps.GetByDateRange() = %v, %v, want none", sleeps, err)
	}
	workouts, err := repo.Workouts.GetByDateRange(t.Context(), start, end, nil)
	if err != nil || len(workouts.Records) != 0 {
		t.Errorf("Workouts.GetByDateRange() = %v, %v, want none", workouts, err)
	}
}

func TestClear(t *testing.T) {
	t.Parallel()

	db, err := sqlite.New(t.Context(), sqlite.DefaultConfig(filepath.Join(t.TempDir(), "test.db")))
	if err != nil {
		t.Fatalf("sqlite.New() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	repo := New(db)

	now := time.Now()
	if err := repo.Cycles.Upsert(t.Context(), &whoop.Cycle{ID: 1, Start: now}); err != nil {
		t.Fatalf("Upsert() error = %v", err)
	}
	if err := repo.FetchedRanges.Add(t.Context(), EntityCycles, FetchedRange{Start: now, End: now, FetchedAt: now}); err != nil {
		t.Fatalf("Add() error = %v", err)
	}
	if err := Clear(t.Context(), db); err != nil {
		t.Fatalf("Clear() error = %v", err)
	}

	cycle, err := repo.Cycles.Get(t.Context(), 1)
	if err != nil || cycle != nil {
		t.Errorf("Cycles.Get() = %v, %v, want none", cycle, err)
	}
	ranges, err := repo.FetchedRanges.List(t.Context(), EntityCycles, now, now)
	if err != nil || len(ranges) != 0 {
		t.Errorf("FetchedRanges.List() = %v, %v, want none", ranges, err)
	}
}
