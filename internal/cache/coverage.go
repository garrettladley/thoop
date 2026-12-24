package cache

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/garrettladley/thoop/internal/client/whoop"
	"github.com/garrettladley/thoop/internal/repository"
)

// settledAfter is how old a date must be before new records for it become unlikely.
// A sleep, for example, only appears after it ends, up to a day after it began.
const settledAfter = 48 * time.Hour

// isCovered reports whether the cache holds all of entity's records from start to end.
func (s *Service) isCovered(ctx context.Context, entity repository.Entity, start, end time.Time) bool {
	if s.repo == nil {
		return false
	}
	ranges, err := s.repo.FetchedRanges.List(ctx, entity, start, end)
	return err == nil && covers(ranges, start, end, time.Now())
}

// covers reports whether ranges, ordered by start, together cover start to end. Dates
// that have settled are trusted for as long as historical data, others only briefly.
func covers(ranges []repository.FetchedRange, start, end, now time.Time) bool {
	reached := start
	for _, r := range ranges {
		if r.Start.After(reached) {
			return false
		}
		age := now.Sub(r.FetchedAt)
		if age > historicalRefreshAfter {
			continue
		}
		if settled := now.Add(-settledAfter); age > todayScoredRefreshAfter && r.End.After(settled) {
			r.End = settled
		}
		if r.End.After(reached) {
			reached = r.End
		}
		if !reached.Before(end) {
			return true
		}
	}
	return false
}

// rangeStore is how storeRange handles one kind of record.
type rangeStore[T any, ID comparable] struct {
	entity repository.Entity
	id     func(T) ID
	// within reports whether a record lies entirely within a range. Records that only
	// overlap it belong to neighboring ranges as well.
	within func(record T, start, end time.Time) bool
	upsert func(context.Context, []T) error
	remove func(context.Context, ID) error
}

// storeRange replaces cached, the entity's previously cached records in a range, with
// records, all of them as of the fetch. It is best effort: unless every step succeeds, the
// range is not marked as covered.
func storeRange[T any, ID comparable](
	ctx context.Context,
	s *Service,
	store rangeStore[T, ID],
	fetched repository.FetchedRange,
	cached, records []T,
) error {
	if err := store.upsert(ctx, records); err != nil {
		return fmt.Errorf("store %s: %w", store.entity, err)
	}

	// records that were not returned again have been deleted
	current := make(map[ID]bool, len(records))
	for _, r := range records {
		current[store.id(r)] = true
	}
	for _, r := range cached {
		if id := store.id(r); !current[id] && store.within(r, fetched.Start, fetched.End) {
			if err := store.remove(ctx, id); err != nil {
				return fmt.Errorf("remove from %s: %w", store.entity, err)
			}
		}
	}

	if err := s.repo.FetchedRanges.DeleteBefore(ctx, fetched.FetchedAt.Add(-historicalRefreshAfter)); err != nil {
		return fmt.Errorf("forget old ranges: %w", err)
	}
	if err := s.repo.FetchedRanges.Add(ctx, store.entity, fetched); err != nil {
		return fmt.Errorf("add fetched range: %w", err)
	}
	return nil
}

func (s *Service) storeCycles(ctx context.Context, fetched repository.FetchedRange, cached, records []whoop.Cycle) {
	if s.repo == nil {
		return
	}
	_ = storeRange(ctx, s, rangeStore[whoop.Cycle, int64]{
		entity: repository.EntityCycles,
		id:     func(c whoop.Cycle) int64 { return c.ID },
		within: cycleWithin,
		upsert: s.repo.Cycles.UpsertBatch,
		remove: s.repo.Cycles.Delete,
	}, fetched, cached, records)
}

// storeRecoveries needs the cycles the cached recoveries belong to, as recoveries have no
// dates of their own.
func (s *Service) storeRecoveries(ctx context.Context, fetched repository.FetchedRange, cycles []whoop.Cycle, cached, records []whoop.Recovery) {
	if s.repo == nil {
		return
	}
	_ = storeRange(ctx, s, rangeStore[whoop.Recovery, int64]{
		entity: repository.EntityRecoveries,
		id:     func(r whoop.Recovery) int64 { return r.CycleID },
		within: func(r whoop.Recovery, start, end time.Time) bool {
			return recoveryWithin(r, cycles, start, end)
		},
		upsert: s.repo.Recoveries.UpsertBatch,
		remove: s.repo.Recoveries.Delete,
	}, fetched, cached, records)
}

func (s *Service) storeSleeps(ctx context.Context, fetched repository.FetchedRange, cached, records []whoop.Sleep) {
	if s.repo == nil {
		return
	}
	_ = storeRange(ctx, s, rangeStore[whoop.Sleep, string]{
		entity: repository.EntitySleeps,
		id:     func(sl whoop.Sleep) string { return sl.ID },
		within: func(sl whoop.Sleep, start, end time.Time) bool { return sl.Start.After(start) && sl.End.Before(end) },
		upsert: s.repo.Sleeps.UpsertBatch,
		remove: s.repo.Sleeps.Delete,
	}, fetched, cached, records)
}

func (s *Service) storeWorkouts(ctx context.Context, fetched repository.FetchedRange, cached, records []whoop.Workout) {
	if s.repo == nil {
		return
	}
	_ = storeRange(ctx, s, rangeStore[whoop.Workout, string]{
		entity: repository.EntityWorkouts,
		id:     func(w whoop.Workout) string { return w.ID },
		within: func(w whoop.Workout, start, end time.Time) bool { return w.Start.After(start) && w.End.Before(end) },
		upsert: s.repo.Workouts.UpsertBatch,
		remove: s.repo.Workouts.Delete,
	}, fetched, cached, records)
}

func cycleWithin(c whoop.Cycle, start, end time.Time) bool {
	return c.Start.After(start) && c.End != nil && c.End.Before(end)
}

func recoveryWithin(r whoop.Recovery, cycles []whoop.Cycle, start, end time.Time) bool {
	return slices.ContainsFunc(cycles, func(c whoop.Cycle) bool {
		return c.ID == r.CycleID && cycleWithin(c, start, end)
	})
}

// fallback returns cached records, if there are any, when the API failed with err.
func fallback[T any](cached []T, err error) (*DateRangeResult[T], error) {
	if len(cached) == 0 {
		return nil, err
	}
	return &DateRangeResult[T]{Records: cached, FromCache: true, PartialCache: true}, nil
}
