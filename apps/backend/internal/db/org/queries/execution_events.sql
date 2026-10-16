-- name: InsertExecutionEvent :exec
INSERT INTO execution_events (org_id, id, execution_id, ts, kind, detail)
VALUES ($1, $2, $3, $4, $5, $6);

-- name: ListExecutionEventsByExecution :many
SELECT * FROM execution_events
WHERE org_id = sqlc.arg(org_id) AND execution_id = sqlc.arg(execution_id)
ORDER BY ts ASC, id ASC
LIMIT sqlc.arg('limit')::bigint;
