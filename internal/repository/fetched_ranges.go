package repository

import (
	"context"
	"fmt"
	"time"

	litesqlc "github.com/garrettladley/thoop/internal/sqlite/sqlc"
)

// Entity is a kind of record whose fetched ranges are tracked.
type Entity string

const (
	EntityCycles     Entity = "cycles"
	EntityRecoveries Entity = "recoveries"
	EntitySleeps     Entity = "sleeps"
	EntityWorkouts   Entity = "workouts"
)

// FetchedRange is a date range whose records were all fetched and stored.
type FetchedRange struct {
	Start, End time.Time
	FetchedAt  time.Time
}

type FetchedRangeRepository interface {
	// Add records that all of entity's records in r are stored.
	Add(ctx context.Context, entity Entity, r FetchedRange) error
	// List returns the ranges that touch start to end, ordered by start.
	List(ctx context.Context, entity Entity, start, end time.Time) ([]FetchedRange, error)
	// DeleteBefore forgets ranges fetched before t.
	DeleteBefore(ctx context.Context, t time.Time) error
}

type fetchedRangeRepo struct {
	q litesqlc.Querier
}

func (r *fetchedRangeRepo) Add(ctx context.Context, entity Entity, fetched FetchedRange) error {
	err := r.q.UpsertFetchedRange(ctx, litesqlc.UpsertFetchedRangeParams{
		Entity:     string(entity),
		RangeStart: fetched.Start.UTC(),
		RangeEnd:   fetched.End.UTC(),
		FetchedAt:  fetched.FetchedAt.UTC(),
	})
	if err != nil {
		return fmt.Errorf("%w", err)
	}
	return nil
}

func (r *fetchedRangeRepo) List(ctx context.Context, entity Entity, start, end time.Time) ([]FetchedRange, error) {
	rows, err := r.q.GetFetchedRanges(ctx, litesqlc.GetFetchedRangesParams{
		Entity:     string(entity),
		RangeStart: start.UTC(),
		RangeEnd:   end.UTC(),
	})
	if err != nil {
		return nil, fmt.Errorf("%w", err)
	}
	ranges := make([]FetchedRange, 0, len(rows))
	for _, row := range rows {
		ranges = append(ranges, FetchedRange{Start: row.RangeStart, End: row.RangeEnd, FetchedAt: row.FetchedAt})
	}
	return ranges, nil
}

func (r *fetchedRangeRepo) DeleteBefore(ctx context.Context, t time.Time) error {
	if err := r.q.DeleteFetchedRangesBefore(ctx, t.UTC()); err != nil {
		return fmt.Errorf("%w", err)
	}
	return nil
}

// Clear deletes all cached WHOOP data.
func Clear(ctx context.Context, q litesqlc.Querier) error {
	// the ranges first, as they vouch for the records
	for _, deleteAll := range []func(context.Context) error{
		q.DeleteAllFetchedRanges, q.DeleteAllCycles, q.DeleteAllRecoveries, q.DeleteAllSleeps, q.DeleteAllWorkouts,
	} {
		if err := deleteAll(ctx); err != nil {
			return fmt.Errorf("clearing cache: %w", err)
		}
	}
	return nil
}
