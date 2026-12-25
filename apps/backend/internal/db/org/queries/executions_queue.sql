-- name: FindPendingRetryChild :one
-- The still-pending retry child a now-crashed parent spawned, if any. Used by
-- the zombie-cancel path: when a daemon keeps reporting a run the scheduler
-- already gave up on (and retried), the pending retry must be cancelled so the
-- task never runs twice concurrently. retry_of_execution_id links child->parent.
SELECT * FROM executions
WHERE org_id = $1 AND retry_of_execution_id = $2
  AND status = 'pending'
ORDER BY retry_attempt ASC, id ASC
LIMIT 1;

-- name: IncrementDispatchAttempts :exec
UPDATE executions
SET dispatch_attempts = dispatch_attempts + 1,
    dispatch_after    = $1,
    updated_at        = $2
WHERE org_id = $4 AND id = $3 AND status = 'pending';

-- name: DeferQueuePending :exec
-- Queue-behavior backoff: pushes dispatch_after out by a small delay when a
-- pending execution can't claim a concurrency slot yet. Unlike offline backoff
-- this MUST NOT touch dispatch_attempts: a run legitimately waiting behind a
-- long-running sibling would otherwise accrue attempts and be reaped as
-- abandoned after MaxAttempts cycles even though the runner is perfectly
-- healthy. queued_at keeps the first deferral time so a freed slot can find
-- the row (RewindQueuedByRunner).
UPDATE executions
SET dispatch_after = sqlc.arg(dispatch_after),
    queued_at      = COALESCE(queued_at, sqlc.arg(now)),
    updated_at     = sqlc.arg(now)
WHERE org_id = sqlc.arg(org_id) AND id = sqlc.arg(id) AND status = 'pending';

-- name: RewindQueuedByRunner :exec
-- A concurrency slot on the runner was freed: make its slot-waiting pending
-- rows due now so the terminal wake bump dispatches them instead of waiting
-- out the queue fallback. Served by idx_executions_runner_pending.
UPDATE executions
SET dispatch_after = sqlc.arg(now),
    updated_at     = sqlc.arg(now)
WHERE org_id = sqlc.arg(org_id)
  AND runner_id = sqlc.arg(runner_id)
  AND status = 'pending'
  AND queued_at IS NOT NULL
  AND dispatch_after > sqlc.arg(now);

-- name: ResetPendingDispatchAfter :exec
-- Rewinds offline-backoff deferrals for one runner's pending executions so
-- the backlog becomes due immediately, and resets their attempts: the reap
-- threshold counts one unbroken outage. Called on runner reconnect; without
-- it the rows would sit out the rest of their (up to 24h) backoff even
-- though the runner is online again. Only offline deferrals bump
-- dispatch_attempts on a pending row, so a row waiting out a retry backoff
-- (attempts 0) keeps its time.
UPDATE executions
SET dispatch_after    = $1,
    dispatch_attempts = 0,
    updated_at        = $2
WHERE org_id = $4
  AND runner_id = $3
  AND status = 'pending'
  AND dispatch_attempts > 0
  AND dispatch_after > $1;

-- name: DeferOfflinePendingByRunner :execrows
-- Bulk offline-backoff defer for one runner's entire DUE pending backlog in a
-- single UPDATE: bumps dispatch_attempts and recomputes dispatch_after via a
-- CASE that mirrors offlinebackoff.Schedule (epoch-ms ladder
-- 1m/5m/30m/1h/6h/24h). An offline runner with N pending rows therefore costs
-- O(1) writes per cycle instead of N IncrementDispatchAttempts calls + N
-- execution_events inserts. The `dispatch_attempts < @max_attempts` guard
-- leaves exhausted rows (>= offlinebackoff.MaxAttempts) untouched so the
-- per-row reap path can terminalize them. The CASE is pinned to the Go ladder
-- by a guard test (internal/db/org/sqlc), so the two cannot silently drift.
-- Returns rows affected (the deferred backlog size) for the per-cycle summary
-- log + dispatch metric.
UPDATE executions
SET dispatch_attempts = dispatch_attempts + 1,
    dispatch_after    = sqlc.arg(now)::bigint + CASE
        WHEN dispatch_attempts <= 0 THEN 60000
        WHEN dispatch_attempts = 1 THEN 300000
        WHEN dispatch_attempts = 2 THEN 1800000
        WHEN dispatch_attempts = 3 THEN 3600000
        WHEN dispatch_attempts = 4 THEN 21600000
        ELSE 86400000
    END,
    updated_at        = @now
WHERE org_id = @org_id
  AND runner_id = @runner_id
  AND status = 'pending'
  AND (dispatch_after IS NULL OR dispatch_after <= @now)
  AND dispatch_attempts < @max_attempts;

-- name: QueueCounts :one
-- What the queue cap weighs a new run of a task against, in one snapshot: a
-- run between the counts as pending and as active would otherwise count twice.
-- waiting is the task's pending runs without its retries, which the cap leaves
-- out. A service run ('v') holds no runner slot. runner_id lets this seek
-- idx_executions_runner_pending and read only the runner's backlog and active
-- rows, not its history.
SELECT COUNT(*) FILTER (WHERE e.task_id = sqlc.arg(task_id) AND e.status = 'pending'
                          AND e.retry_of_execution_id IS NULL)::bigint AS waiting,
       COUNT(*) FILTER (WHERE e.task_id = sqlc.arg(task_id) AND e.status <> 'pending')::bigint AS task_active,
       COUNT(*) FILTER (WHERE e.status <> 'pending' AND e.triggered_by <> 'v')::bigint AS runner_active,
       COALESCE((SELECT r.concurrency_limit FROM runners r
                 WHERE r.org_id = sqlc.arg(org_id) AND r.id = sqlc.arg(runner_id)), 0)::bigint AS runner_limit
FROM executions e
WHERE e.org_id = sqlc.arg(org_id) AND e.runner_id = sqlc.arg(runner_id)
  AND e.status IN ('pending', 'dispatched', 'running', 'stopping');

-- name: ActiveConcurrencyByRunner :many
-- Authoritative per-runner count of slot-holding executions, zero-filled for
-- EVERY runner that enforces a concurrency_limit (not a plain GROUP BY over
-- executions). The worker's Sync is lower-only and blind to
-- any key absent from its input map, so a counter leaked to >0 (a Release
-- missed after the terminal UPDATE, by a bug or an early return) can only be
-- repaired
-- while the runner still has active rows; once the last one drains, a plain
-- GROUP BY would stop emitting that runner and the leak would ride out its
-- 2h TTL instead of being caught here. Runners with no limit are listed only
-- while something runs on them: a limit set later must count those runs. The
-- correlated COUNT seeks idx_executions_runner_pending on (runner_id, status),
-- so it reads only the active rows, never the runner's history. A service run
-- ('v') holds no slot: its daemon started it, never the dispatcher.
SELECT r.id AS runner_id,
       (
           SELECT COUNT(*) FROM executions e
           WHERE e.org_id = r.org_id
             AND e.runner_id = r.id
             AND e.status IN ('dispatched', 'running', 'stopping')
             AND e.triggered_by <> 'v'
       )::bigint AS n
FROM runners r
WHERE r.org_id = $1
  AND (r.concurrency_limit IS NOT NULL OR EXISTS (
      SELECT 1 FROM executions a
      WHERE a.org_id = r.org_id AND a.runner_id = r.id
        AND a.status IN ('dispatched', 'running', 'stopping')
        AND a.triggered_by <> 'v'));

-- name: ActiveConcurrencyByTask :many
-- Task-scoped sibling of ActiveConcurrencyByRunner; same zero-fill rationale.
-- e.runner_id = t.runner_id adds no filtering (an execution copies its task's
-- runner_id at insert, and no task update ever changes runner_id) but lets
-- the COUNT seek idx_executions_runner_pending on (runner_id, status) instead
-- of reading the task's whole history through a task_id index.
SELECT t.id AS task_id,
       (
           SELECT COUNT(*) FROM executions e
           WHERE e.org_id = t.org_id
             AND e.runner_id = t.runner_id
             AND e.task_id = t.id
             AND e.status IN ('dispatched', 'running', 'stopping')
       )::bigint AS n
FROM tasks t
WHERE t.org_id = $1
  AND (t.concurrency_limit IS NOT NULL OR t.id IN (
      SELECT a.task_id FROM runners r
      JOIN executions a ON a.org_id = r.org_id AND a.runner_id = r.id
      WHERE r.org_id = $1 AND a.status IN ('dispatched', 'running', 'stopping')));

-- name: CountActiveByConnection :many
-- Per-connection count of in-flight executions for one runner, so the runner
-- overview can show what each node is currently running (cluster) and the
-- runner's total in-flight (host). NULL-connection rows (pending, not yet
-- dispatched) are excluded; an in-flight execution always has a connection.
SELECT runner_connection_id AS connection_id, COUNT(*) AS n FROM executions
WHERE org_id = $1 AND runner_id = $2
  AND runner_connection_id IS NOT NULL
  AND status IN ('dispatched', 'running', 'stopping')
GROUP BY runner_connection_id;

-- name: OldestPendingByRunnerTask :one
-- The run the queue cap drops for a newer one; a retry doesn't count against
-- the cap, so it isn't dropped for it either. Seeks
-- idx_executions_runner_pending and sorts only the (queue-capped) backlog.
SELECT * FROM executions
WHERE org_id = $1 AND runner_id = $2 AND task_id = $3 AND status = 'pending'
  AND retry_of_execution_id IS NULL
ORDER BY id ASC
LIMIT 1;

-- name: TerminateCandidateByRunnerTask :one
-- The sibling a concurrencyBehavior=terminate task stops to make room for a
-- new run: one already stopping if any (its stop is in flight, so stopping
-- another would over-stop), else the oldest dispatched/running one. Seeks
-- idx_executions_runner_pending, so only the runner's active rows are read.
SELECT * FROM executions
WHERE org_id = $1 AND runner_id = $2 AND task_id = $3
  AND status IN ('dispatched', 'running', 'stopping')
ORDER BY (status = 'stopping') DESC, id ASC
LIMIT 1;
