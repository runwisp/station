-- name: SoftDeleteExecutionsByRetention :execrows
-- Soft-deletes terminal executions for a task that exceed retention
-- thresholds; the 7-day hard-delete sweep (ListExpiredSoftDeleted)
-- reaps them later, so log archives survive the retention window's grace.
-- keep_n: keep this many most-recent runs; 0 leaves only the age clamp (live
-- rows stay excluded by the status filter, so the new pending row survives).
-- age_threshold: epoch-ms; rows finished before this are eligible. Pass 0
-- to disable the time-based clamp (then only keep_n governs).
-- batch: at most this many rows, oldest first. Each insert evicts about one
-- row, so a small batch keeps up and drains a backlog (a lowered keep_n,
-- history from before retention applied) a few rows per run instead of in
-- one burst. The scan walks idx_executions_task_live, live rows only.
-- now: the soft-delete timestamp.
UPDATE executions
SET deleted_at = sqlc.arg(now)::bigint, updated_at = sqlc.arg(now)::bigint
WHERE executions.org_id = sqlc.arg(org_id)
  AND executions.deleted_at IS NULL            -- load-bearing: never re-stamp, or the 7-day clock never expires
  AND executions.id IN (
      SELECT e.id FROM executions AS e
      WHERE e.org_id = sqlc.arg(org_id)
        AND e.task_id = sqlc.arg(task_id)
        AND e.deleted_at IS NULL
        AND e.status NOT IN ('pending', 'dispatched', 'running', 'stopping')
        AND e.task_counter <= (
            SELECT COALESCE(MAX(e2.task_counter), 0)
            FROM executions AS e2
            WHERE e2.org_id = sqlc.arg(org_id) AND e2.task_id = sqlc.arg(task_id)
        ) - sqlc.arg(keep_n)::bigint
        AND (sqlc.arg(age_threshold)::bigint = 0 OR (e.finished_at IS NOT NULL AND e.finished_at < sqlc.arg(age_threshold)::bigint))
      ORDER BY e.task_counter ASC
      LIMIT sqlc.arg(batch)::bigint
  );

-- name: ListExpiredSoftDeleted :many
-- The 7-day sweep, step 1: the oldest soft-deleted rows (retention-evicted or
-- user-trashed alike - one unified trash) whose grace period has lapsed. The
-- caller deletes their archives, then the rows (HardDeleteExecutionsByIDs), so
-- a failed archive delete keeps the rows and is retried.
SELECT id, log_path FROM executions
WHERE org_id = sqlc.arg(org_id)::text AND deleted_at IS NOT NULL AND deleted_at < sqlc.arg(cutoff)::bigint
ORDER BY deleted_at ASC LIMIT sqlc.arg('limit')::bigint;

-- name: HardDeleteExecutionsByIDs :execrows
-- The 7-day sweep, step 2. Re-checks the cutoff so a row restored meanwhile
-- survives. ids_json is a JSON array of execution IDs.
DELETE FROM executions
WHERE org_id = sqlc.arg(org_id)::text
  AND id IN (SELECT jsonb_array_elements_text(sqlc.arg(ids_json)::text::jsonb))
  AND deleted_at IS NOT NULL AND deleted_at < sqlc.arg(cutoff)::bigint;

-- name: ListLogPathsByRunner :many
-- Archives to purge before a runner delete cascades its executions away.
SELECT log_path FROM executions WHERE org_id = $1 AND runner_id = $2 AND log_path IS NOT NULL;

-- name: ListLogPathsByTask :many
-- Archives to purge before a task delete cascades its executions away.
SELECT log_path FROM executions WHERE org_id = $1 AND task_id = $2 AND log_path IS NOT NULL;
