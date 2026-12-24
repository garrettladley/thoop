-- name: UpsertFetchedRange :exec
INSERT INTO fetched_ranges (entity, range_start, range_end, fetched_at)
VALUES (?, ?, ?, ?)
ON CONFLICT(entity, range_start, range_end) DO UPDATE SET
    fetched_at = excluded.fetched_at;

-- name: GetFetchedRanges :many
SELECT * FROM fetched_ranges
WHERE entity = sqlc.arg(entity) AND range_start <= sqlc.arg(range_end) AND range_end >= sqlc.arg(range_start)
ORDER BY range_start;

-- name: DeleteFetchedRangesBefore :exec
DELETE FROM fetched_ranges WHERE fetched_at < sqlc.arg(fetched_before);

-- name: DeleteAllFetchedRanges :exec
DELETE FROM fetched_ranges;
