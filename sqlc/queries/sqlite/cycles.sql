-- name: UpsertCycle :exec
INSERT INTO cycles (id, user_id, created_at, updated_at, start, end, timezone_offset, score_state, score_json, fetched_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
ON CONFLICT(id) DO UPDATE SET
    user_id = excluded.user_id,
    created_at = excluded.created_at,
    updated_at = excluded.updated_at,
    start = excluded.start,
    end = excluded.end,
    timezone_offset = excluded.timezone_offset,
    score_state = excluded.score_state,
    score_json = excluded.score_json,
    fetched_at = CURRENT_TIMESTAMP;

-- name: GetCycle :one
SELECT * FROM cycles WHERE id = ?;

-- name: GetLatestCycles :many
SELECT * FROM cycles ORDER BY start DESC LIMIT ?;

-- name: GetCyclesByDateRange :many
SELECT * FROM cycles
WHERE start < sqlc.arg(range_end)
  AND (end >= sqlc.arg(range_start) OR (end IS NULL AND fetched_at >= sqlc.arg(range_start)))
ORDER BY start DESC
LIMIT sqlc.arg(limit);

-- name: GetCyclesByDateRangeCursor :many
SELECT * FROM cycles
WHERE start < sqlc.arg(range_end)
  AND (end >= sqlc.arg(range_start) OR (end IS NULL AND fetched_at >= sqlc.arg(range_start))) AND start < sqlc.arg(cursor)
ORDER BY start DESC
LIMIT sqlc.arg(limit);

-- name: GetPendingCycles :many
SELECT * FROM cycles WHERE score_state = 'PENDING_SCORE' ORDER BY start DESC;

-- name: GetCycleByDate :one
SELECT * FROM cycles
WHERE start < sqlc.arg(day_end)
  AND (end >= sqlc.arg(day_start) OR (end IS NULL AND fetched_at >= sqlc.arg(day_start)))
ORDER BY start DESC LIMIT 1;

-- name: DeleteCycle :exec
DELETE FROM cycles WHERE id = ?;

-- name: DeleteAllCycles :exec
DELETE FROM cycles;
