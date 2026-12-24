package repository

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"

	"github.com/garrettladley/thoop/internal/client/whoop"
	litesqlc "github.com/garrettladley/thoop/internal/sqlite/sqlc"
	go_json "github.com/goccy/go-json"
)

type recoveryRepo struct {
	q litesqlc.Querier
}

func (r *recoveryRepo) Upsert(ctx context.Context, recovery *whoop.Recovery) error {
	var scoreJSON *string
	if recovery.Score != nil {
		data, err := go_json.Marshal(recovery.Score)
		if err != nil {
			return fmt.Errorf("%w", err)
		}
		scoreJSON = new(string(data))
	}

	err := r.q.UpsertRecovery(ctx, litesqlc.UpsertRecoveryParams{
		CycleID:    recovery.CycleID,
		SleepID:    recovery.SleepID,
		UserID:     recovery.UserID,
		CreatedAt:  recovery.CreatedAt,
		UpdatedAt:  recovery.UpdatedAt,
		ScoreState: string(recovery.ScoreState),
		ScoreJson:  scoreJSON,
	})
	if err != nil {
		return fmt.Errorf("%w", err)
	}
	return nil
}

func (r *recoveryRepo) UpsertBatch(ctx context.Context, recoveries []whoop.Recovery) error {
	for i := range recoveries {
		if err := r.Upsert(ctx, &recoveries[i]); err != nil {
			return err
		}
	}
	return nil
}

func (r *recoveryRepo) Get(ctx context.Context, cycleID int64) (*whoop.Recovery, error) {
	row, err := r.q.GetRecovery(ctx, cycleID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w", err)
	}
	return r.toDomain(row)
}

// GetByCycleIDs returns the recoveries for the given cycles, in the order of cycleIDs.
func (r *recoveryRepo) GetByCycleIDs(ctx context.Context, cycleIDs []int64) ([]whoop.Recovery, error) {
	if len(cycleIDs) == 0 {
		return []whoop.Recovery{}, nil
	}

	rows, err := r.q.GetRecoveriesByCycleIDs(ctx, cycleIDs)
	if err != nil {
		return nil, fmt.Errorf("%w", err)
	}

	position := make(map[int64]int, len(cycleIDs))
	for i, id := range cycleIDs {
		position[id] = i
	}
	slices.SortFunc(rows, func(a, b litesqlc.Recovery) int {
		return cmp.Compare(position[a.CycleID], position[b.CycleID])
	})
	return r.toDomainSlice(rows)
}

func (r *recoveryRepo) toDomain(row litesqlc.Recovery) (*whoop.Recovery, error) {
	recovery := &whoop.Recovery{
		CycleID:    row.CycleID,
		SleepID:    row.SleepID,
		UserID:     row.UserID,
		CreatedAt:  row.CreatedAt,
		UpdatedAt:  row.UpdatedAt,
		ScoreState: whoop.ScoreState(row.ScoreState),
		FetchedAt:  row.FetchedAt,
	}

	if row.ScoreJson != nil {
		var score whoop.RecoveryScore
		if err := go_json.Unmarshal([]byte(*row.ScoreJson), &score); err != nil {
			return nil, fmt.Errorf("%w", err)
		}
		recovery.Score = &score
	}

	return recovery, nil
}

func (r *recoveryRepo) toDomainSlice(rows []litesqlc.Recovery) ([]whoop.Recovery, error) {
	recoveries := make([]whoop.Recovery, 0, len(rows))
	for _, row := range rows {
		recovery, err := r.toDomain(row)
		if err != nil {
			return nil, err
		}
		recoveries = append(recoveries, *recovery)
	}
	return recoveries, nil
}

func (r *recoveryRepo) Delete(ctx context.Context, cycleID int64) error {
	err := r.q.DeleteRecovery(ctx, cycleID)
	if err != nil {
		return fmt.Errorf("%w", err)
	}
	return nil
}

func (r *recoveryRepo) DeleteBySleepID(ctx context.Context, sleepID string) error {
	err := r.q.DeleteRecoveryBySleepID(ctx, sleepID)
	if err != nil {
		return fmt.Errorf("%w", err)
	}
	return nil
}
