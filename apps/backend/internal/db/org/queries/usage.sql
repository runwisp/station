-- name: ListExecutionUsage :many
SELECT chunk, start_at, data FROM execution_usage
WHERE org_id = $1 AND execution_id = $2
ORDER BY chunk;

-- name: LastExecutionUsage :one
SELECT chunk, start_at, data FROM execution_usage
WHERE org_id = $1 AND execution_id = $2
ORDER BY chunk DESC
LIMIT 1;

-- name: SaveExecutionUsage :exec
-- Chunks only grow, so the longer copy wins whatever order two syncs finish in.
-- Inserts nothing for a run that was deleted meanwhile.
INSERT INTO execution_usage (org_id, execution_id, chunk, start_at, data)
SELECT e.org_id, e.id, sqlc.arg(chunk), sqlc.arg(start_at), sqlc.arg(data)
FROM executions e WHERE e.org_id = sqlc.arg(org_id) AND e.id = sqlc.arg(execution_id)
ON CONFLICT (org_id, execution_id, chunk) DO UPDATE SET data = excluded.data
WHERE length(excluded.data) > length(execution_usage.data);

-- name: AddUsageDaemon :exec
INSERT INTO usage_daemons (org_id, runner_id, fingerprint, rolled_until)
VALUES ($1, $2, $3, $4)
ON CONFLICT DO NOTHING;

-- name: UsageRolledUntil :one
SELECT rolled_until FROM usage_daemons
WHERE org_id = $1 AND runner_id = $2 AND fingerprint = $3;

-- name: SetUsageRolledUntil :exec
UPDATE usage_daemons SET rolled_until = $4
WHERE org_id = $1 AND runner_id = $2 AND fingerprint = $3;

-- name: AddUsageMinutes :execrows
INSERT INTO usage_minutes (org_id, runner_id, fingerprint, start_at, data)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT DO NOTHING;

-- name: ListUsageMinutes :many
SELECT start_at, data FROM usage_minutes
WHERE org_id = sqlc.arg(org_id) AND runner_id = sqlc.arg(runner_id) AND fingerprint = sqlc.arg(fingerprint)
  AND start_at >= sqlc.arg(from_ms) AND start_at < sqlc.arg(to_ms)
ORDER BY start_at;

-- name: GetUsageTotals :one
SELECT data FROM usage_totals
WHERE org_id = $1 AND runner_id = $2 AND fingerprint = $3 AND bucket_hours = $4 AND start_at = $5;

-- name: SaveUsageTotals :exec
INSERT INTO usage_totals (org_id, runner_id, fingerprint, bucket_hours, start_at, data)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (org_id, runner_id, fingerprint, bucket_hours, start_at) DO UPDATE SET data = excluded.data;

-- name: DeleteOldUsageMinutes :exec
-- Only those that are in usage_totals already.
DELETE FROM usage_minutes m USING usage_daemons d
WHERE d.org_id = sqlc.arg(org_id) AND m.org_id = d.org_id AND m.runner_id = d.runner_id AND m.fingerprint = d.fingerprint
  AND m.start_at < LEAST(d.rolled_until, sqlc.arg(before_ms)::bigint);

-- name: ListStaleUsageDaemons :many
-- Daemons that went silent before their last minutes were added to usage_totals.
SELECT d.runner_id, d.fingerprint, d.rolled_until FROM usage_daemons d
WHERE d.org_id = sqlc.arg(org_id) AND EXISTS (
    SELECT 1 FROM usage_minutes m
    WHERE m.org_id = d.org_id AND m.runner_id = d.runner_id AND m.fingerprint = d.fingerprint
      AND m.start_at >= d.rolled_until AND m.start_at < sqlc.arg(before_ms));

-- name: DeleteOldUsageTotals :exec
DELETE FROM usage_totals t USING usage_daemons d
WHERE d.org_id = sqlc.arg(org_id) AND t.org_id = d.org_id AND t.runner_id = d.runner_id AND t.fingerprint = d.fingerprint
  AND ((t.bucket_hours = 1 AND t.start_at < sqlc.arg(before_ms))
    OR (t.bucket_hours = 24 AND t.start_at < sqlc.arg(before_month_ms)));

-- name: DeleteSilentUsageDaemons :exec
DELETE FROM usage_daemons WHERE org_id = $1 AND rolled_until < $2;

-- name: ReadUsage :many
-- What the daemons of the runners (runners_json, an array of ids; NULL: all)
-- used from from_ms on, in one statement so nothing is counted twice while it
-- moves from usage_minutes to usage_totals. bucket_hours 0: only the minutes.
-- Otherwise the totals of that length, plus the minutes they don't have yet
-- (bucket_hours 0 in the result).
SELECT 0::bigint AS bucket_hours, m.start_at, m.runner_id, m.data
FROM usage_daemons d
JOIN usage_minutes m ON m.org_id = d.org_id AND m.runner_id = d.runner_id AND m.fingerprint = d.fingerprint
    AND m.start_at >= GREATEST(sqlc.arg(from_ms)::bigint, CASE WHEN sqlc.arg(bucket_hours)::bigint = 0 THEN 0 ELSE d.rolled_until END)
    AND m.start_at < sqlc.arg(to_ms)
WHERE d.org_id = sqlc.arg(org_id)
  AND (sqlc.narg(runners_json)::text IS NULL OR d.runner_id IN (SELECT jsonb_array_elements_text(sqlc.narg(runners_json)::text::jsonb)))
UNION ALL
SELECT t.bucket_hours, t.start_at, t.runner_id, t.data
FROM usage_daemons d
JOIN usage_totals t ON t.org_id = d.org_id AND t.runner_id = d.runner_id AND t.fingerprint = d.fingerprint
    AND t.bucket_hours = sqlc.arg(bucket_hours)::bigint
    AND t.start_at >= sqlc.arg(totals_from_ms) AND t.start_at < sqlc.arg(to_ms)
WHERE d.org_id = sqlc.arg(org_id)
  AND (sqlc.narg(runners_json)::text IS NULL OR d.runner_id IN (SELECT jsonb_array_elements_text(sqlc.narg(runners_json)::text::jsonb)));

-- name: LastUsageMinutes :one
-- The runner's newest report.
SELECT m.start_at, m.data FROM usage_minutes m
WHERE m.org_id = $1 AND m.runner_id = $2
ORDER BY m.start_at DESC
LIMIT 1;

-- name: LastUsageRoll :one
SELECT COALESCE(MAX(rolled_until), 0)::bigint FROM usage_daemons
WHERE org_id = $1 AND runner_id = $2;

-- name: ListUsageTasks :many
-- The tasks a history names, by id or by name.
SELECT id, runner_id, name, kind, task_display_name(org_id, runner_id, id, name, compose_service)::text AS display_name FROM tasks
WHERE org_id = sqlc.arg(org_id)
  AND (id IN (SELECT jsonb_array_elements_text(sqlc.arg(ids_json)::text::jsonb))
       OR (runner_id IN (SELECT jsonb_array_elements_text(sqlc.arg(runners_json)::text::jsonb))
           AND name IN (SELECT jsonb_array_elements_text(sqlc.arg(names_json)::text::jsonb))));
