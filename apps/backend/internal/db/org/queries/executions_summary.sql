-- name: SummarizeExecutions :one
-- Org-wide run-health rollup for the dashboard summary widget. Every read is
-- bounded so the cost does not grow with kept history:
--
-- * total/succeeded/failed/last_failure_at/total_success_duration_ms cover
--   only the window: id >= since_id, where since_id is the smallest ULID of
--   the window start. Execution ids are ULIDs minted at enqueue time, so this
--   is a primary-key range read (no extra index needed).
-- * pending counts every pending row through the idx_executions_pending_due
--   partial index (only live pending rows live there).
-- * active counts every in-flight row, one (runner_id, status) index seek
--   per runner (idx_executions_runner_pending; status leads no index). Rows of a
--   deleted runner are gone with it (ON DELETE CASCADE).
--
-- Pending and in-flight rows are never soft-deleted (only terminal rows are),
-- so those two counts need no deleted_at filter. Soft-deleted rows are excluded
-- from the window so the numbers match the history lists. 'stopped'/'skip'
-- rows count toward total but neither success nor failure (a user-cancelled or
-- concurrency-skipped run is not a failure).
--
-- Every column is wrapped in COALESCE + ::bigint so sqlc emits a non-null
-- int64 (a bare SUM/MAX types as interface{} or scans NULL into a non-pointer
-- int64 and errors). last_failure_at uses 0 as its "no failures"
-- sentinel (finished_at is epoch-ms so 0 can never be a real terminal time),
-- which the repo maps back to a nil *time.Time.
SELECT
    COUNT(*)::bigint AS total,
    COALESCE(SUM(CASE WHEN e.status = 'ok' THEN 1 ELSE 0 END), 0)::bigint AS succeeded,
    COALESCE(SUM(CASE WHEN e.status IN ('err', 'timeout', 'crashed') THEN 1 ELSE 0 END), 0)::bigint AS failed,
    (
        SELECT COALESCE(SUM((
            SELECT COUNT(*) FROM executions a
            WHERE a.org_id = r.org_id AND a.runner_id = r.id
              AND a.status IN ('dispatched', 'running', 'stopping')
        )), 0) FROM runners r WHERE r.org_id = sqlc.arg(org_id)
    )::bigint AS active,
    (SELECT COUNT(*) FROM executions p WHERE p.org_id = sqlc.arg(org_id) AND p.status = 'pending')::bigint AS pending,
    COALESCE(MAX(CASE WHEN e.status IN ('err', 'timeout', 'crashed') THEN e.finished_at END), 0)::bigint AS last_failure_at,
    COALESCE(SUM(CASE
        WHEN e.status = 'ok' AND e.started_at IS NOT NULL AND e.finished_at IS NOT NULL
        THEN e.finished_at - e.started_at
        ELSE 0
    END), 0)::bigint AS total_success_duration_ms
FROM executions e
WHERE e.org_id = sqlc.arg(org_id) AND e.id >= sqlc.arg(since_id) AND e.deleted_at IS NULL;

-- name: CountExecutionsByHour :many
-- Per-hour outcome counts behind the dashboard's 24h bar chart. Same bounded
-- read and soft-delete rule as SummarizeExecutions: id >= since_id is a
-- primary-key range on the ULID (minted at enqueue). A run lands in the UTC
-- hour of its started_at, or of created_at while it has not started.
-- Hours with no runs are absent; the caller fills them with zeros. "other" is
-- every row in the hour that is neither a success nor a failure (stopped,
-- skip, pending, in-flight), so the three counts sum to the hour's total.
SELECT
    (COALESCE(e.started_at, e.created_at) / 3600000 * 3600000)::bigint AS hour_start,
    COALESCE(SUM(CASE WHEN e.status = 'ok' THEN 1 ELSE 0 END), 0)::bigint AS succeeded,
    COALESCE(SUM(CASE WHEN e.status IN ('err', 'timeout', 'crashed') THEN 1 ELSE 0 END), 0)::bigint AS failed,
    COALESCE(SUM(CASE WHEN e.status IN ('ok', 'err', 'timeout', 'crashed') THEN 0 ELSE 1 END), 0)::bigint AS other
FROM executions e
WHERE e.org_id = sqlc.arg(org_id) AND e.id >= sqlc.arg(since_id) AND e.deleted_at IS NULL
GROUP BY 1
ORDER BY 1;
