package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/garrettladley/thoop/internal/client/whoop"
	litesqlc "github.com/garrettladley/thoop/internal/sqlite/sqlc"
	"github.com/garrettladley/thoop/internal/xtime"
	go_json "github.com/goccy/go-json"
)

type cycleRepo struct {
	q litesqlc.Querier
}

func (r *cycleRepo) Upsert(ctx context.Context, cycle *whoop.Cycle) error {
	var scoreJSON *string
	if cycle.Score != nil {
		data, err := go_json.Marshal(cycle.Score)
		if err != nil {
			return fmt.Errorf("%w", err)
		}
		scoreJSON = new(string(data))
	}

	var end *time.Time
	if cycle.End != nil {
		end = new(cycle.End.UTC())
	}

	err := r.q.UpsertCycle(ctx, litesqlc.UpsertCycleParams{
		ID:             cycle.ID,
		UserID:         cycle.UserID,
		CreatedAt:      cycle.CreatedAt,
		UpdatedAt:      cycle.UpdatedAt,
		Start:          cycle.Start.UTC(),
		End:            end,
		TimezoneOffset: cycle.TimezoneOffset,
		ScoreState:     string(cycle.ScoreState),
		ScoreJson:      scoreJSON,
	})
	if err != nil {
		return fmt.Errorf("%w", err)
	}
	return nil
}

func (r *cycleRepo) Get(ctx context.Context, id int64) (*whoop.Cycle, error) {
	row, err := r.q.GetCycle(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w", err)
	}
	return r.toDomain(row)
}

// GetByDate returns the latest cycle that overlaps date, like the API does. A cycle still
// in progress is only known to last until it was fetched.
func (r *cycleRepo) GetByDate(ctx context.Context, date time.Time) (*whoop.Cycle, error) {
	dayStart := xtime.StartOfDay(date)
	dayEnd := xtime.StartOfNextDay(date)

	row, err := r.q.GetCycleByDate(ctx, litesqlc.GetCycleByDateParams{
		DayStart: new(dayStart.UTC()),
		DayEnd:   dayEnd.UTC(),
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w", err)
	}
	return r.toDomain(row)
}

func (r *cycleRepo) GetLatest(ctx context.Context, limit int) ([]whoop.Cycle, error) {
	rows, err := r.q.GetLatestCycles(ctx, int64(limit))
	if err != nil {
		return nil, fmt.Errorf("%w", err)
	}
	return r.toDomainSlice(rows)
}

func (r *cycleRepo) UpsertBatch(ctx context.Context, cycles []whoop.Cycle) error {
	for i := range cycles {
		if err := r.Upsert(ctx, &cycles[i]); err != nil {
			return err
		}
	}
	return nil
}

func (r *cycleRepo) GetByDateRange(ctx context.Context, start, end time.Time, cursor *CursorParams) (*CursorResult[whoop.Cycle], error) {
	limit := int64(DefaultPageSize)
	if cursor != nil && cursor.Limit > 0 {
		limit = int64(cursor.Limit)
	}

	fetchLimit := limit + 1

	var rows []litesqlc.Cycle
	var err error

	if cursor != nil && cursor.Cursor != nil {
		rows, err = r.q.GetCyclesByDateRangeCursor(ctx, litesqlc.GetCyclesByDateRangeCursorParams{
			RangeStart: new(start.UTC()),
			RangeEnd:   end.UTC(),
			Cursor:     cursor.Cursor.UTC(),
			Limit:      fetchLimit,
		})
	} else {
		rows, err = r.q.GetCyclesByDateRange(ctx, litesqlc.GetCyclesByDateRangeParams{
			RangeStart: new(start.UTC()),
			RangeEnd:   end.UTC(),
			Limit:      fetchLimit,
		})
	}
	if err != nil {
		return nil, fmt.Errorf("%w", err)
	}

	hasMore := int64(len(rows)) > limit
	if hasMore {
		rows = trimPage(rows, func(row litesqlc.Cycle) time.Time { return row.Start })
	}

	cycles, err := r.toDomainSlice(rows)
	if err != nil {
		return nil, err
	}

	result := &CursorResult[whoop.Cycle]{
		Records: cycles,
	}

	if hasMore && len(cycles) > 0 {
		result.NextCursor = new(cycles[len(cycles)-1].Start)
	}

	return result, nil
}

func (r *cycleRepo) GetPending(ctx context.Context) ([]whoop.Cycle, error) {
	rows, err := r.q.GetPendingCycles(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w", err)
	}
	return r.toDomainSlice(rows)
}

func (r *cycleRepo) toDomain(row litesqlc.Cycle) (*whoop.Cycle, error) {
	cycle := &whoop.Cycle{
		ID:             row.ID,
		UserID:         row.UserID,
		CreatedAt:      row.CreatedAt,
		UpdatedAt:      row.UpdatedAt,
		Start:          row.Start,
		End:            row.End,
		TimezoneOffset: row.TimezoneOffset,
		ScoreState:     whoop.ScoreState(row.ScoreState),
		FetchedAt:      row.FetchedAt,
	}

	if row.ScoreJson != nil {
		var score whoop.CycleScore
		if err := go_json.Unmarshal([]byte(*row.ScoreJson), &score); err != nil {
			return nil, fmt.Errorf("%w", err)
		}
		cycle.Score = &score
	}

	return cycle, nil
}

func (r *cycleRepo) toDomainSlice(rows []litesqlc.Cycle) ([]whoop.Cycle, error) {
	cycles := make([]whoop.Cycle, 0, len(rows))
	for _, row := range rows {
		cycle, err := r.toDomain(row)
		if err != nil {
			return nil, err
		}
		cycles = append(cycles, *cycle)
	}
	return cycles, nil
}

func (r *cycleRepo) Delete(ctx context.Context, id int64) error {
	err := r.q.DeleteCycle(ctx, id)
	if err != nil {
		return fmt.Errorf("%w", err)
	}
	return nil
}
