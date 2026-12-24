package cache

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/garrettladley/thoop/internal/client/whoop"
	"github.com/garrettladley/thoop/internal/repository"
	"github.com/garrettladley/thoop/internal/xtime"
)

// Service implements CacheService by wrapping a repository and API client.
type Service struct {
	client           *whoop.Client
	repo             *repository.Repository
	stalenessChecker StalenessChecker
}

// NewService creates a CacheService with the given dependencies.
func NewService(client *whoop.Client, repo *repository.Repository) *Service {
	return &Service{
		client:           client,
		repo:             repo,
		stalenessChecker: NewDefaultStalenessChecker(),
	}
}

// WithStalenessChecker sets a custom staleness checker.
func (s *Service) WithStalenessChecker(checker StalenessChecker) *Service {
	s.stalenessChecker = checker
	return s
}

// SetAPIKey updates the API key on the underlying whoop client.
func (s *Service) SetAPIKey(apiKey string) {
	if s.client != nil {
		s.client.SetAPIKey(apiKey)
	}
}

// GetCycleForDate fetches the cycle for a date, checking cache first.
func (s *Service) GetCycleForDate(ctx context.Context, date time.Time) (*CacheResult[*whoop.Cycle], error) {
	start := xtime.StartOfDay(date)
	end := xtime.StartOfNextDay(date)

	// 1. try cache first
	var cached *whoop.Cycle
	if s.repo != nil {
		cached, _ = s.repo.Cycles.GetByDate(ctx, date)
	}
	if cached != nil && !s.shouldRefreshCycle(cached) {
		// if the cycle ended on this date, a later one that is not cached may have begun
		isLatest := cached.End == nil || !cached.End.Before(end)
		if isLatest || s.isCovered(ctx, repository.EntityCycles, start, end) {
			return &CacheResult[*whoop.Cycle]{Data: cached, FromCache: true}, nil
		}
	}

	// 2. cache miss or stale - fetch from API
	if s.client == nil {
		return &CacheResult[*whoop.Cycle]{Data: cached, FromCache: cached != nil, PartialCache: cached != nil}, nil
	}

	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	cycles, err := s.client.Cycle.List(ctx, &whoop.ListParams{
		Limit: 1,
		Start: &start,
		End:   &end,
	})
	if err != nil {
		if cached != nil {
			return &CacheResult[*whoop.Cycle]{Data: cached, FromCache: true, PartialCache: true}, nil
		}
		return nil, fmt.Errorf("list cycles: %w", err)
	}

	if len(cycles.Records) == 0 {
		return &CacheResult[*whoop.Cycle]{Data: nil, FromCache: false}, nil
	}

	cycle := &cycles.Records[0]

	// 3. store to cache for future use
	if s.repo != nil {
		_ = s.repo.Cycles.Upsert(ctx, cycle)
	}

	return &CacheResult[*whoop.Cycle]{Data: cycle, FromCache: false}, nil
}

// GetRecoveryForCycle fetches a recovery by cycle ID.
func (s *Service) GetRecoveryForCycle(ctx context.Context, cycleID int64) (*CacheResult[*whoop.Recovery], error) {
	// 1. try cache first
	var cached *whoop.Recovery
	if s.repo != nil {
		cached, _ = s.repo.Recoveries.Get(ctx, cycleID)
	}
	if cached != nil && !s.stalenessChecker.ShouldRefresh(cached.ScoreState, cached.CreatedAt, cached.FetchedAt) {
		return &CacheResult[*whoop.Recovery]{Data: cached, FromCache: true}, nil
	}

	// 2. cache miss or stale - fetch from API
	if s.client == nil {
		return &CacheResult[*whoop.Recovery]{Data: cached, FromCache: cached != nil, PartialCache: cached != nil}, nil
	}

	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	recovery, err := s.client.Cycle.GetRecovery(ctx, cycleID)
	if err != nil {
		if cached != nil {
			return &CacheResult[*whoop.Recovery]{Data: cached, FromCache: true, PartialCache: true}, nil
		}
		return nil, fmt.Errorf("get recovery for cycle %d: %w", cycleID, err)
	}

	// 3. store to cache
	if s.repo != nil && recovery != nil {
		_ = s.repo.Recoveries.Upsert(ctx, recovery)
	}

	return &CacheResult[*whoop.Recovery]{Data: recovery, FromCache: false}, nil
}

// GetSleepForCycle fetches sleep data for a cycle ID.
func (s *Service) GetSleepForCycle(ctx context.Context, cycleID int64) (*CacheResult[*whoop.Sleep], error) {
	// 1. try cache first
	var cached *whoop.Sleep
	if s.repo != nil {
		cached, _ = s.repo.Sleeps.GetByCycleID(ctx, cycleID)
	}
	if cached != nil && !s.stalenessChecker.ShouldRefresh(cached.ScoreState, cached.Start, cached.FetchedAt) {
		return &CacheResult[*whoop.Sleep]{Data: cached, FromCache: true}, nil
	}

	// 2. Ccche miss or stale - fetch from API
	if s.client == nil {
		return &CacheResult[*whoop.Sleep]{Data: cached, FromCache: cached != nil, PartialCache: cached != nil}, nil
	}

	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	sleep, err := s.client.Cycle.GetSleep(ctx, cycleID)
	if err != nil {
		if cached != nil {
			return &CacheResult[*whoop.Sleep]{Data: cached, FromCache: true, PartialCache: true}, nil
		}
		return nil, fmt.Errorf("get sleep for cycle %d: %w", cycleID, err)
	}

	// 3. store to cache
	if s.repo != nil && sleep != nil {
		_ = s.repo.Sleeps.Upsert(ctx, sleep)
	}

	return &CacheResult[*whoop.Sleep]{Data: sleep, FromCache: false}, nil
}

// GetWorkoutsForDateRange fetches workouts within a date range.
func (s *Service) GetWorkoutsForDateRange(ctx context.Context, start, end time.Time) (*CacheResult[[]whoop.Workout], error) {
	// 1. try cache first
	cached := s.loadWorkouts(ctx, start, end)
	if s.isCovered(ctx, repository.EntityWorkouts, start, end) && !slices.ContainsFunc(cached, s.shouldRefreshWorkout) {
		return &CacheResult[[]whoop.Workout]{Data: cached, FromCache: true}, nil
	}
	if s.client == nil {
		return &CacheResult[[]whoop.Workout]{Data: cached, FromCache: true, PartialCache: true}, nil
	}

	fetched := repository.FetchedRange{Start: start, End: end, FetchedAt: time.Now()}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	// 2. fetch from API
	var allWorkouts []whoop.Workout
	var nextToken *string

	for {
		resp, err := s.client.Workout.List(ctx, &whoop.ListParams{
			Limit:     25,
			Start:     &start,
			End:       &end,
			NextToken: nextToken,
		})
		if err != nil {
			if len(cached) > 0 {
				return &CacheResult[[]whoop.Workout]{Data: cached, FromCache: true, PartialCache: true}, nil
			}
			return nil, fmt.Errorf("list workouts: %w", err)
		}
		allWorkouts = append(allWorkouts, resp.Records...)
		if !resp.HasMore() {
			break
		}
		nextToken = resp.NextToken
	}

	// 3. store to cache
	s.storeWorkouts(ctx, fetched, cached, allWorkouts)

	// 4. sort by start time (earliest first) to match SQL ordering
	slices.SortFunc(allWorkouts, func(a, b whoop.Workout) int {
		return a.Start.Compare(b.Start)
	})

	return &CacheResult[[]whoop.Workout]{Data: allWorkouts, FromCache: false}, nil
}

// GetCyclesForRange fetches cycles within a date range.
func (s *Service) GetCyclesForRange(ctx context.Context, start, end time.Time) (*DateRangeResult[whoop.Cycle], error) {
	return s.fetchRangeWithCache(ctx, start, end)
}

// GetRecoveriesForRange fetches recoveries within a date range.
func (s *Service) GetRecoveriesForRange(ctx context.Context, start, end time.Time) (*DateRangeResult[whoop.Recovery], error) {
	return s.fetchRecoveriesForRange(ctx, start, end)
}

// GetSleepsForRange fetches sleeps within a date range.
func (s *Service) GetSleepsForRange(ctx context.Context, start, end time.Time) (*DateRangeResult[whoop.Sleep], error) {
	return s.fetchSleepsForRange(ctx, start, end)
}

// GetCalendarRecoveries fetches recovery data for a calendar month.
// This is optimized to only fetch recoveries (not cycles), since
// the calendar only needs recovery scores for coloring days.
func (s *Service) GetCalendarData(ctx context.Context, month time.Time) (*CalendarData, error) {
	startOfMonth := time.Date(month.Year(), month.Month(), 1, 0, 0, 0, 0, month.Location())
	endOfMonth := startOfMonth.AddDate(0, 1, 0)

	// 1. check cache for existing data
	cachedRecoveries, cachedCycles, cachedDates := s.loadCalendarCache(ctx, startOfMonth, endOfMonth)

	// 2. find missing date ranges (always check - don't skip based on coverage percentage)
	missingRanges := s.findMissingRanges(startOfMonth, endOfMonth, cachedDates)

	// 3. fetch missing data from API
	if s.client == nil {
		if len(cachedRecoveries) > 0 {
			return &CalendarData{Recoveries: cachedRecoveries, Cycles: cachedCycles, FromCache: true}, nil
		}
		return &CalendarData{}, nil
	}

	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	var fetchedRecoveries []whoop.Recovery
	var fetchedCycles []whoop.Cycle
	var fetchErr error

	for _, r := range missingRanges {
		var (
			rangeCycles     []whoop.Cycle
			rangeRecoveries []whoop.Recovery
			cycleErr        error
			recoveryErr     error
			wg              sync.WaitGroup
		)

		wg.Add(2)

		go func(start, end time.Time) {
			defer wg.Done()
			var cycleToken *string
			for {
				params := &whoop.ListParams{
					Limit:     25,
					Start:     &start,
					End:       &end,
					NextToken: cycleToken,
				}
				resp, err := s.client.Cycle.List(ctx, params)
				if err != nil {
					cycleErr = err
					return
				}
				rangeCycles = append(rangeCycles, resp.Records...)
				if !resp.HasMore() {
					return
				}
				cycleToken = resp.NextToken
			}
		}(r.start, r.end)

		go func(start, end time.Time) {
			defer wg.Done()
			var recoveryToken *string
			for {
				params := &whoop.ListParams{
					Limit:     25,
					Start:     &start,
					End:       &end,
					NextToken: recoveryToken,
				}
				resp, err := s.client.Recovery.List(ctx, params)
				if err != nil {
					recoveryErr = err
					return
				}
				rangeRecoveries = append(rangeRecoveries, resp.Records...)
				if !resp.HasMore() {
					return
				}
				recoveryToken = resp.NextToken
			}
		}(r.start, r.end)

		wg.Wait()

		fetchErr = cmp.Or(fetchErr, cycleErr, recoveryErr)
		fetchedCycles = append(fetchedCycles, rangeCycles...)
		fetchedRecoveries = append(fetchedRecoveries, rangeRecoveries...)
	}

	// 4. store fetched data to cache
	if s.repo != nil {
		if len(fetchedCycles) > 0 {
			_ = s.repo.Cycles.UpsertBatch(ctx, fetchedCycles)
		}
		if len(fetchedRecoveries) > 0 {
			_ = s.repo.Recoveries.UpsertBatch(ctx, fetchedRecoveries)
		}
	}

	// 5. merge cached and fetched data
	allRecoveries := MergeRecoverySlices(cachedRecoveries, fetchedRecoveries)
	allCycles := MergeCycleSlices(cachedCycles, fetchedCycles)

	// if we got nothing and had cached data, return cached
	if len(allRecoveries) == 0 && len(cachedRecoveries) > 0 {
		return &CalendarData{Recoveries: cachedRecoveries, Cycles: cachedCycles, FromCache: true}, nil
	}

	// partial data is still worth showing, but a failure with none is not an empty month
	if fetchErr != nil && len(allRecoveries) == 0 && len(allCycles) == 0 {
		return nil, fmt.Errorf("fetch calendar data: %w", fetchErr)
	}

	return &CalendarData{
		Recoveries: allRecoveries,
		Cycles:     allCycles,
		FromCache:  len(fetchedRecoveries) == 0,
	}, nil
}

// GetHistoricalData fetches bundled historical data for charts.
func (s *Service) GetHistoricalData(ctx context.Context, referenceDate time.Time, days int) (*HistoricalData, error) {
	startOfDay := xtime.StartOfDay(referenceDate)
	endOfDay := xtime.StartOfNextDay(referenceDate)
	startDate := startOfDay.AddDate(0, 0, -days)

	// 1. load all cached data from SQLite
	cachedCycles := s.loadCycles(ctx, startDate, endOfDay)
	cachedRecoveries := s.loadRecoveries(ctx, cachedCycles)
	cachedSleeps := s.loadSleeps(ctx, startDate, endOfDay)

	// 2. use the cache if it is complete and fresh
	fromCache := &HistoricalData{
		Cycles:     cachedCycles,
		Recoveries: cachedRecoveries,
		Sleeps:     cachedSleeps,
		FromCache:  true,
	}
	isCovered := !slices.ContainsFunc(
		[]repository.Entity{repository.EntityCycles, repository.EntityRecoveries, repository.EntitySleeps},
		func(entity repository.Entity) bool { return !s.isCovered(ctx, entity, startDate, endOfDay) },
	)
	if isCovered &&
		!slices.ContainsFunc(cachedCycles, s.shouldRefreshCycleValue) &&
		!s.shouldRefreshRecoveries(cachedRecoveries, cachedCycles, startDate) &&
		!slices.ContainsFunc(cachedSleeps, s.shouldRefreshSleep) {
		return fromCache, nil
	}

	// 3. cache incomplete - fetch from API
	fromCache.PartialCache = true
	if s.client == nil {
		return fromCache, nil
	}

	fetched := repository.FetchedRange{Start: startDate, End: endOfDay, FetchedAt: time.Now()}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	var (
		allRecoveries []whoop.Recovery
		allCycles     []whoop.Cycle
		allSleeps     []whoop.Sleep
		recoveryErr   error
		cycleErr      error
		sleepErr      error
		wg            sync.WaitGroup
	)

	wg.Add(2)

	go func() {
		defer wg.Done()
		var nextToken *string
		for {
			params := &whoop.ListParams{
				Limit:     25,
				Start:     &startDate,
				End:       &endOfDay,
				NextToken: nextToken,
			}
			resp, err := s.client.Cycle.List(ctx, params)
			if err != nil {
				cycleErr = err
				return
			}
			allCycles = append(allCycles, resp.Records...)
			if !resp.HasMore() {
				return
			}
			nextToken = resp.NextToken
		}
	}()

	go func() {
		defer wg.Done()
		var nextToken *string
		for {
			params := &whoop.ListParams{
				Limit:     25,
				Start:     &startDate,
				End:       &endOfDay,
				NextToken: nextToken,
			}
			resp, err := s.client.Sleep.List(ctx, params)
			if err != nil {
				sleepErr = err
				return
			}
			allSleeps = append(allSleeps, resp.Records...)
			if !resp.HasMore() {
				return
			}
			nextToken = resp.NextToken
		}
	}()

	// fetch recoveries in main goroutine
	var nextToken *string
	for {
		params := &whoop.ListParams{
			Limit:     25,
			Start:     &startDate,
			End:       &endOfDay,
			NextToken: nextToken,
		}
		resp, err := s.client.Recovery.List(ctx, params)
		if err != nil {
			recoveryErr = err
			break
		}
		allRecoveries = append(allRecoveries, resp.Records...)
		if !resp.HasMore() {
			break
		}
		nextToken = resp.NextToken
	}

	wg.Wait()

	if err := cmp.Or(recoveryErr, cycleErr, sleepErr); err != nil {
		if len(cachedCycles) > 0 {
			return fromCache, nil
		}
		return nil, fmt.Errorf("fetch historical data: %w", err)
	}

	// 4. store fetched data to SQLite
	s.storeCycles(ctx, fetched, cachedCycles, allCycles)
	s.storeSleeps(ctx, fetched, cachedSleeps, allSleeps)
	s.storeRecoveries(ctx, fetched, cachedCycles, cachedRecoveries, allRecoveries)

	return &HistoricalData{
		Cycles:     allCycles,
		Recoveries: allRecoveries,
		Sleeps:     allSleeps,
		FromCache:  false,
	}, nil
}

// shouldRefreshCycle applies the staleness rules to a cycle. A cycle usually starts the
// evening before, so one that has not ended counts as today's rather than historical.
func (s *Service) shouldRefreshCycle(c *whoop.Cycle) bool {
	dataDate := c.Start
	if c.End == nil {
		dataDate = time.Now()
	}
	return s.stalenessChecker.ShouldRefresh(c.ScoreState, dataDate, c.FetchedAt)
}

func (s *Service) shouldRefreshCycleValue(c whoop.Cycle) bool { return s.shouldRefreshCycle(&c) }

// shouldRefreshRecoveries applies the staleness rules to the recoveries of cycles in a
// range from start. The recovery of a cycle that began earlier may lie before the range,
// so fetching the range again might never refresh it.
func (s *Service) shouldRefreshRecoveries(recoveries []whoop.Recovery, cycles []whoop.Cycle, start time.Time) bool {
	earlier := make(map[int64]bool)
	for _, c := range cycles {
		if c.End != nil && c.Start.Before(start) {
			earlier[c.ID] = true
		}
	}
	return slices.ContainsFunc(recoveries, func(r whoop.Recovery) bool {
		return !earlier[r.CycleID] && s.stalenessChecker.ShouldRefresh(r.ScoreState, r.CreatedAt, r.FetchedAt)
	})
}

func (s *Service) shouldRefreshSleep(sl whoop.Sleep) bool {
	return s.stalenessChecker.ShouldRefresh(sl.ScoreState, sl.Start, sl.FetchedAt)
}

func (s *Service) shouldRefreshWorkout(w whoop.Workout) bool {
	return s.stalenessChecker.ShouldRefresh(w.ScoreState, w.Start, w.FetchedAt)
}

// dateKey returns the calendar date of t in loc. Cached times are in UTC, so they must
// be converted before being matched against the days of a requested range.
func dateKey(t time.Time, loc *time.Location) string {
	return t.In(loc).Format(time.DateOnly)
}

// loadWorkouts loads the cached workouts from start to end, however old they are.
func (s *Service) loadWorkouts(ctx context.Context, start, end time.Time) []whoop.Workout {
	if s.repo == nil {
		return nil
	}
	records, err := collectCursorRecords(ctx, func(cursor *time.Time) (*repository.CursorResult[whoop.Workout], error) {
		return s.repo.Workouts.GetByDateRange(ctx, start, end, &repository.CursorParams{Limit: repository.DefaultPageSize, Cursor: cursor})
	})
	if err != nil {
		return nil
	}
	return records
}

// loadCycles loads the cached cycles from start to end, however old they are.
func (s *Service) loadCycles(ctx context.Context, start, end time.Time) []whoop.Cycle {
	if s.repo == nil {
		return nil
	}
	records, err := collectCursorRecords(ctx, func(cursor *time.Time) (*repository.CursorResult[whoop.Cycle], error) {
		return s.repo.Cycles.GetByDateRange(ctx, start, end, &repository.CursorParams{Limit: repository.DefaultPageSize, Cursor: cursor})
	})
	if err != nil {
		return nil
	}
	return records
}

// loadSleeps loads the cached sleeps from start to end, however old they are.
func (s *Service) loadSleeps(ctx context.Context, start, end time.Time) []whoop.Sleep {
	if s.repo == nil {
		return nil
	}
	records, err := collectCursorRecords(ctx, func(cursor *time.Time) (*repository.CursorResult[whoop.Sleep], error) {
		return s.repo.Sleeps.GetByDateRange(ctx, start, end, &repository.CursorParams{Limit: repository.DefaultPageSize, Cursor: cursor})
	})
	if err != nil {
		return nil
	}
	return records
}

// loadRecoveries loads the cached recoveries of cycles, however old they are.
func (s *Service) loadRecoveries(ctx context.Context, cycles []whoop.Cycle) []whoop.Recovery {
	if s.repo == nil {
		return nil
	}
	cycleIDs := make([]int64, len(cycles))
	for i, c := range cycles {
		cycleIDs[i] = c.ID
	}
	recoveries, err := s.repo.Recoveries.GetByCycleIDs(ctx, cycleIDs)
	if err != nil {
		return nil
	}
	return recoveries
}

// loadCalendarCache loads cached cycles and recoveries for calendar display.
func (s *Service) loadCalendarCache(ctx context.Context, start, end time.Time) ([]whoop.Recovery, []whoop.Cycle, map[string]bool) {
	if s.repo == nil {
		return nil, nil, nil
	}

	cycles, err := collectCursorRecords(ctx, func(cursor *time.Time) (*repository.CursorResult[whoop.Cycle], error) {
		return s.repo.Cycles.GetByDateRange(ctx, start, end, &repository.CursorParams{Limit: repository.DefaultPageSize, Cursor: cursor})
	})
	if err != nil || len(cycles) == 0 {
		return nil, nil, nil
	}

	cycleIDs := make([]int64, len(cycles))
	cycleStartByID := make(map[int64]time.Time, len(cycles))

	for i, c := range cycles {
		cycleIDs[i] = c.ID
		cycleStartByID[c.ID] = c.Start
	}

	recoveries, err := s.repo.Recoveries.GetByCycleIDs(ctx, cycleIDs)
	if err != nil {
		return nil, cycles, nil
	}

	// only mark dates as cached if we have BOTH cycle AND recovery
	cachedDates := make(map[string]bool)
	for _, r := range recoveries {
		if s.stalenessChecker.ShouldRefresh(r.ScoreState, r.CreatedAt, r.FetchedAt) {
			continue
		}
		if cycleStart, ok := cycleStartByID[r.CycleID]; ok {
			cachedDates[dateKey(cycleStart, start.Location())] = true
		}
	}

	return recoveries, cycles, cachedDates
}

func collectCursorRecords[T any](ctx context.Context, fetch func(*time.Time) (*repository.CursorResult[T], error)) ([]T, error) {
	var records []T
	var cursor *time.Time

	for {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("collect cursor records: %w", err)
		}

		result, err := fetch(cursor)
		if err != nil {
			return records, fmt.Errorf("fetch cursor page: %w", err)
		}
		if result == nil {
			return records, nil
		}
		records = append(records, result.Records...)
		if result.NextCursor == nil {
			return records, nil
		}
		cursor = result.NextCursor
	}
}

type dateRange struct {
	start, end time.Time
}

// findMissingRanges identifies date ranges not covered by cached data.
func (s *Service) findMissingRanges(start, end time.Time, cachedDates map[string]bool) []dateRange {
	if len(cachedDates) == 0 {
		return []dateRange{{start: start, end: end}}
	}

	var ranges []dateRange
	var rangeStart *time.Time

	for d := start; d.Before(end); d = d.AddDate(0, 0, 1) {
		dateKey := d.Format("2006-01-02")
		isCached := cachedDates[dateKey]

		if !isCached && rangeStart == nil {
			t := d
			rangeStart = &t
		} else if isCached && rangeStart != nil {
			ranges = append(ranges, dateRange{start: *rangeStart, end: d})
			rangeStart = nil
		}
	}

	if rangeStart != nil {
		ranges = append(ranges, dateRange{start: *rangeStart, end: end})
	}

	return ranges
}

// fetchRangeWithCache fetches cycles for a range with caching.
func (s *Service) fetchRangeWithCache(ctx context.Context, start, end time.Time) (*DateRangeResult[whoop.Cycle], error) {
	// 1. try cache
	cached := s.loadCycles(ctx, start, end)
	if s.isCovered(ctx, repository.EntityCycles, start, end) && !slices.ContainsFunc(cached, s.shouldRefreshCycleValue) {
		return &DateRangeResult[whoop.Cycle]{Records: cached, FromCache: true}, nil
	}

	// 2. fetch from API
	if s.client == nil {
		return &DateRangeResult[whoop.Cycle]{Records: cached, FromCache: true, PartialCache: true}, nil
	}

	fetched := repository.FetchedRange{Start: start, End: end, FetchedAt: time.Now()}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	var allCycles []whoop.Cycle
	var nextToken *string

	for {
		params := &whoop.ListParams{
			Limit:     25,
			Start:     &start,
			End:       &end,
			NextToken: nextToken,
		}
		resp, err := s.client.Cycle.List(ctx, params)
		if err != nil {
			return fallback(cached, fmt.Errorf("list cycles: %w", err))
		}
		allCycles = append(allCycles, resp.Records...)
		if !resp.HasMore() {
			break
		}
		nextToken = resp.NextToken
	}

	// 3. store to cache
	s.storeCycles(ctx, fetched, cached, allCycles)

	return &DateRangeResult[whoop.Cycle]{Records: allCycles, FromCache: false}, nil
}

// fetchRecoveriesForRange fetches recoveries for a range with caching.
func (s *Service) fetchRecoveriesForRange(ctx context.Context, start, end time.Time) (*DateRangeResult[whoop.Recovery], error) {
	// for recoveries, we first need cycles to get cycle IDs
	cyclesResult, err := s.fetchRangeWithCache(ctx, start, end)
	if err != nil {
		return nil, err
	}

	if len(cyclesResult.Records) == 0 {
		return &DateRangeResult[whoop.Recovery]{Records: nil, FromCache: cyclesResult.FromCache, PartialCache: cyclesResult.PartialCache}, nil
	}

	// 1. try cache
	cached := s.loadRecoveries(ctx, cyclesResult.Records)
	if s.isCovered(ctx, repository.EntityRecoveries, start, end) && !s.shouldRefreshRecoveries(cached, cyclesResult.Records, start) {
		return &DateRangeResult[whoop.Recovery]{Records: cached, FromCache: true}, nil
	}

	// fetch from API
	if s.client == nil {
		return &DateRangeResult[whoop.Recovery]{Records: cached, FromCache: true, PartialCache: true}, nil
	}

	fetched := repository.FetchedRange{Start: start, End: end, FetchedAt: time.Now()}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	var allRecoveries []whoop.Recovery
	var nextToken *string

	for {
		params := &whoop.ListParams{
			Limit:     25,
			Start:     &start,
			End:       &end,
			NextToken: nextToken,
		}
		resp, err := s.client.Recovery.List(ctx, params)
		if err != nil {
			return fallback(cached, fmt.Errorf("list recoveries: %w", err))
		}
		allRecoveries = append(allRecoveries, resp.Records...)
		if !resp.HasMore() {
			break
		}
		nextToken = resp.NextToken
	}

	s.storeRecoveries(ctx, fetched, cyclesResult.Records, cached, allRecoveries)

	return &DateRangeResult[whoop.Recovery]{Records: allRecoveries, FromCache: false}, nil
}

// fetchSleepsForRange fetches sleeps for a range with caching.
func (s *Service) fetchSleepsForRange(ctx context.Context, start, end time.Time) (*DateRangeResult[whoop.Sleep], error) {
	// 1. try cache
	cached := s.loadSleeps(ctx, start, end)
	if s.isCovered(ctx, repository.EntitySleeps, start, end) && !slices.ContainsFunc(cached, s.shouldRefreshSleep) {
		return &DateRangeResult[whoop.Sleep]{Records: cached, FromCache: true}, nil
	}

	// 2. fetch from API
	if s.client == nil {
		return &DateRangeResult[whoop.Sleep]{Records: cached, FromCache: true, PartialCache: true}, nil
	}

	fetched := repository.FetchedRange{Start: start, End: end, FetchedAt: time.Now()}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	var allSleeps []whoop.Sleep
	var nextToken *string

	for {
		params := &whoop.ListParams{
			Limit:     25,
			Start:     &start,
			End:       &end,
			NextToken: nextToken,
		}
		resp, err := s.client.Sleep.List(ctx, params)
		if err != nil {
			return fallback(cached, fmt.Errorf("list sleeps: %w", err))
		}
		allSleeps = append(allSleeps, resp.Records...)
		if !resp.HasMore() {
			break
		}
		nextToken = resp.NextToken
	}

	// 3. store to cache
	s.storeSleeps(ctx, fetched, cached, allSleeps)

	return &DateRangeResult[whoop.Sleep]{Records: allSleeps, FromCache: false}, nil
}

// MergeRecoverySlices merges two recovery slices, deduplicating by CycleID.
// b holds the more recently loaded data and wins over a.
func MergeRecoverySlices(a, b []whoop.Recovery) []whoop.Recovery {
	index := make(map[int64]int, len(a)+len(b))
	result := make([]whoop.Recovery, 0, len(a)+len(b))

	for _, r := range slices.Concat(a, b) {
		if i, ok := index[r.CycleID]; ok {
			result[i] = r
			continue
		}
		index[r.CycleID] = len(result)
		result = append(result, r)
	}

	return result
}

// MergeCycleSlices merges two cycle slices, deduplicating by ID.
// b holds the more recently loaded data and wins over a.
func MergeCycleSlices(a, b []whoop.Cycle) []whoop.Cycle {
	index := make(map[int64]int, len(a)+len(b))
	result := make([]whoop.Cycle, 0, len(a)+len(b))

	for _, c := range slices.Concat(a, b) {
		if i, ok := index[c.ID]; ok {
			result[i] = c
			continue
		}
		index[c.ID] = len(result)
		result = append(result, c)
	}

	return result
}
