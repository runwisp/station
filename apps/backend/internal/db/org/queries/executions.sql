-- name: InsertExecutionPending :one
-- task_counter comes from bumping tasks.execution_counter in the same
-- statement. The bump row-locks the task, so concurrent inserts for one task
-- take numbers one after another. A missing task inserts nothing
-- (sql.ErrNoRows). A failed insert (idempotency conflict) rolls the bump back
-- with it.
WITH counter AS (
    UPDATE tasks SET execution_counter = execution_counter + 1
    WHERE tasks.org_id = sqlc.arg(org_id) AND tasks.id = sqlc.arg(task_id)
    RETURNING execution_counter
)
INSERT INTO executions (
    org_id, id, task_id, schedule_id, runner_id, status, script, input_values,
    retry_of_execution_id, retry_attempt, dispatch_after, priority,
    triggered_by, triggered_by_execution_id, idempotency_key, created_at,
    updated_at, task_counter, triggered_by_user_id
)
SELECT sqlc.arg(org_id), sqlc.arg(id), sqlc.arg(task_id), sqlc.narg(schedule_id), sqlc.arg(runner_id), 'pending',
    sqlc.narg(script), sqlc.narg(input_values), sqlc.narg(retry_of_execution_id),
    sqlc.arg(retry_attempt), sqlc.narg(dispatch_after), sqlc.arg(priority),
    sqlc.arg(triggered_by), sqlc.narg(triggered_by_execution_id),
    sqlc.narg(idempotency_key), sqlc.arg(created_at), sqlc.arg(updated_at),
    counter.execution_counter, sqlc.narg(triggered_by_user_id)
FROM counter
RETURNING *;

-- name: InsertServiceExecution :execrows
-- A service instance's run, which its daemon started on its own, recorded from
-- the first update the station sees of it. It goes in as dispatched (acked,
-- with no ack or terminal deadline: a service runs until it stops), so the
-- running and terminal applies take it from there like any dispatched run,
-- and the pending scheduler never sees it. Every later update of the run
-- lands here too: the NOT EXISTS keeps those from bumping the counter, and
-- ON CONFLICT covers two first updates racing (the loser leaves a gap in the
-- run numbers, nothing else). A run goes in even while the instance's last
-- one still looks active: the daemon ends a run before it starts the next,
-- but the station may apply the reports out of order (one parked after a
-- failed write), and the old run's own report ends it.
WITH counter AS (
    UPDATE tasks SET execution_counter = execution_counter + 1
    WHERE tasks.org_id = sqlc.arg(org_id) AND tasks.id = sqlc.arg(task_id)
      AND NOT EXISTS (SELECT 1 FROM executions e
                      WHERE e.org_id = sqlc.arg(org_id) AND e.id = sqlc.arg(id))
    RETURNING execution_counter
)
INSERT INTO executions (
    org_id, id, task_id, runner_id, runner_connection_id,
    runner_connection_fingerprint, status, triggered_by, service_instance,
    daemon_acked_at, created_at, updated_at, task_counter
)
SELECT sqlc.arg(org_id), sqlc.arg(id), sqlc.arg(task_id), sqlc.arg(runner_id),
    sqlc.arg(connection_id), sqlc.narg(fingerprint), 'dispatched',
    sqlc.arg(triggered_by), sqlc.arg(service_instance), sqlc.arg(created_at),
    sqlc.arg(created_at), sqlc.arg(created_at), counter.execution_counter
FROM counter
ON CONFLICT (org_id, id) DO NOTHING;

-- name: MarkExecutionDispatched :execrows
-- pending -> dispatched. The daemon confirms with the dispatch's ok result before the
-- ack_deadline or the scheduler re-publishes / terminalizes. Returns rows
-- affected: 0 means a concurrent claimant already dispatched (or otherwise
-- moved) the row, so the caller must release its concurrency slot and NOT
-- publish the dispatch cmd. log_path is the chunk prefix of a streamed run
-- (logobject.ChunkPrefix), NULL otherwise.
UPDATE executions
SET status                        = 'dispatched',
    runner_connection_id          = $1,
    runner_connection_fingerprint = $2,
    expected_terminal_by          = $3,
    ack_deadline                  = $4,
    ack_attempts                  = 0,
    daemon_acked_at               = NULL,
    dispatch_attempts             = dispatch_attempts + 1,
    log_path                      = $5,
    updated_at                    = $6
WHERE org_id = $8 AND id = $7 AND status = 'pending';

-- name: MarkExecutionRedispatched :execrows
-- Ack deadline lapsed with the runner still connected: re-target the (maybe
-- new) connection and arm a fresh deadline. Only valid while unacked.
UPDATE executions
SET runner_connection_id          = $1,
    runner_connection_fingerprint = $2,
    ack_deadline                  = $3,
    ack_attempts                  = ack_attempts + 1,
    dispatch_attempts             = dispatch_attempts + 1,
    updated_at                    = $4
WHERE org_id = $6 AND id = $5 AND status = 'dispatched' AND daemon_acked_at IS NULL;

-- name: MarkExecutionAcked :execrows
-- Daemon confirmed receipt. Clears the ack deadline; the
-- expected_terminal_by reaper remains the backstop for an acked execution
-- that never starts. runner_id (NULL: unchecked) is the runner the ack came
-- from: another runner's frame must not move this execution.
UPDATE executions
SET daemon_acked_at = sqlc.arg(daemon_acked_at),
    ack_deadline    = NULL,
    updated_at      = sqlc.arg(updated_at)
WHERE org_id = sqlc.arg(org_id) AND id = sqlc.arg(id) AND status = 'dispatched' AND daemon_acked_at IS NULL
  AND (sqlc.narg(runner_id)::text IS NULL OR runner_id = sqlc.narg(runner_id));

-- name: MarkExecutionRunning :execrows
-- dispatched -> running on the daemon execution:update(running). For old
-- daemons that answer the dispatch late this doubles as the implicit ack.
-- runner_id (NULL: unchecked) scopes it like MarkExecutionAcked.
UPDATE executions
SET status          = 'running',
    started_at      = sqlc.arg(started_at),
    daemon_acked_at = COALESCE(daemon_acked_at, sqlc.arg(daemon_acked_at)),
    ack_deadline    = NULL,
    updated_at      = sqlc.arg(updated_at)
WHERE org_id = sqlc.arg(org_id) AND id = sqlc.arg(id) AND status = 'dispatched'
  AND (sqlc.narg(runner_id)::text IS NULL OR runner_id = sqlc.narg(runner_id));

-- name: MarkExecutionStopping :execrows
-- dispatched/running -> stopping when the scheduler stops a run; only the
-- winner sends the runner the stop. ack_deadline doubles as the stop deadline; if the daemon never
-- reports a terminal state the sweep terminalizes stopped/abandoned.
UPDATE executions
SET status       = 'stopping',
    ack_deadline = $1,
    updated_at   = $2
WHERE org_id = $4 AND id = $3 AND status IN ('dispatched', 'running');

-- name: MarkExecutionTerminalIfActive :one
-- Exactly-once terminalization guard: the rows-affected result gates every
-- terminal side effect (slot release, retry, trigger fan-out, events).
-- Concurrent terminal writers (statewriter vs disconnect consumer vs
-- ack-timeout sweep vs reaper) race on this UPDATE; exactly one wins.
-- A NULL log_path keeps the stored one: a streamed run's chunk prefix must
-- survive a terminal report that carries no archive.
-- An archive it attaches (not a chunk prefix) gets its log_index_entries
-- row in the same statement, as in AttachExecutionLogArchive. Returns the
-- number of executions rows updated.
WITH ended AS (
    UPDATE executions
    SET status       = $1,
        finished_at  = $2,
        exit_code    = $3,
        end_reason   = $4,
        log_path     = COALESCE($5, log_path),
        log_size     = $6,
        is_failure   = $7,
        peak_memory_bytes = $8,
        cpu_time_ms  = $9,
        ack_deadline = NULL,
        updated_at   = $10,
        signal       = $13,
        log_first_line = COALESCE($14, log_first_line)
    WHERE executions.org_id = $12 AND executions.id = $11 AND status IN ('pending', 'dispatched', 'running', 'stopping')
    RETURNING executions.org_id, executions.id, executions.log_path
), marked AS (
    INSERT INTO log_index_entries (org_id, execution_id)
    SELECT a.org_id, a.id FROM ended a WHERE $5::text IS NOT NULL AND a.log_path NOT LIKE '%/'
    ON CONFLICT DO NOTHING
)
SELECT count(*) FROM ended;

-- name: CorrectLostExecution :one
-- A runner that reconnects after its grace reports how a run really ended,
-- but the station already ended it: crashed/connection-lost (it disconnected)
-- or stopped/abandoned (it never confirmed a stop). Both are guesses, so the
-- runner's report replaces them. Guarded on the guess so it happens at most
-- once and never touches any other terminal row.
-- An archive it attaches gets its log_index_entries row in the same
-- statement, as in AttachExecutionLogArchive. Returns the number of
-- executions rows updated.
WITH corrected AS (
    UPDATE executions
    SET status       = $1,
        finished_at  = $2,
        exit_code    = $3,
        end_reason   = $4,
        log_path     = COALESCE($5, log_path),
        log_size     = COALESCE($6, log_size),
        is_failure   = $7,
        peak_memory_bytes = $8,
        cpu_time_ms  = $9,
        updated_at   = $10,
        signal       = $13,
        log_first_line = COALESCE($14, log_first_line)
    WHERE executions.org_id = $12 AND executions.id = $11
      AND ((status = 'crashed' AND end_reason = 'connection-lost')
        OR (status = 'stopped' AND end_reason = 'abandoned'))
    RETURNING executions.org_id, executions.id, executions.log_path
), marked AS (
    INSERT INTO log_index_entries (org_id, execution_id)
    SELECT a.org_id, a.id FROM corrected a WHERE $5::text IS NOT NULL AND a.log_path NOT LIKE '%/'
    ON CONFLICT DO NOTHING
)
SELECT count(*) FROM corrected;

-- name: StopLostExecution :execrows
-- A user stops a run the station ended crashed/connection-lost, which its
-- runner may still be running: it takes the stop's own guess,
-- stopped/abandoned, until the runner reports. Guarded on the crash so two
-- copies of the stop intent move it (and send the stop) once.
UPDATE executions
SET status = 'stopped', end_reason = 'abandoned', updated_at = $1
WHERE org_id = $3 AND id = $2
  AND status = 'crashed' AND end_reason = 'connection-lost';

-- name: ResumeLostExecution :execrows
-- A runner reconnects still running a run the station ended
-- crashed/connection-lost (its hello lists it): the guess was wrong, so the
-- run reads running again, on the new connection. Guarded on the guess and
-- the runner so it happens at most once and never revives any other row.
UPDATE executions
SET status               = 'running',
    end_reason           = NULL,
    finished_at          = NULL,
    exit_code            = NULL,
    signal               = NULL,
    is_failure           = NULL,
    runner_connection_id = sqlc.arg(runner_connection_id),
    updated_at           = sqlc.arg(updated_at)
WHERE org_id = sqlc.arg(org_id) AND id = sqlc.arg(id) AND runner_id = sqlc.arg(runner_id)
  AND status = 'crashed' AND end_reason = 'connection-lost';

-- name: AttachExecutionLogArchive :one
-- Late log-archive attach: the daemon now sends the terminal update before
-- the archive upload, then a second identical update with logPath/logSize
-- once the PUT succeeds. The second update loses the guarded terminal race
-- by design; this attaches its archive coordinates to the already-terminal
-- row. The log_path guard (NULL, or a streamed run's chunk prefix ending in
-- '/') keeps a competing attach from being overwritten.
-- The run report rides along, filling only what is still NULL: when a
-- Station-side reconciler (timeout, disconnect) won the terminal race, this is
-- the daemon's only chance to record it, at no extra write.
-- An archive (not a chunk prefix) also gets its log_index_entries row, in the
-- same statement: the log indexer's durable work marker. Returns the number
-- of executions rows attached.
WITH attached AS (
    UPDATE executions
    SET log_path   = $1,
        log_size   = $2,
        is_failure = COALESCE(is_failure, $3),
        peak_memory_bytes = COALESCE(peak_memory_bytes, $4),
        cpu_time_ms = COALESCE(cpu_time_ms, $5),
        updated_at = $6,
        signal = COALESCE(signal, $9),
        log_first_line = $10
    WHERE executions.org_id = $8 AND executions.id = $7
      AND status IN ('ok', 'err', 'timeout', 'crashed', 'stopped', 'skip')
      AND (log_path IS NULL OR log_path LIKE '%/')
    RETURNING executions.org_id, executions.id, executions.log_path
), marked AS (
    INSERT INTO log_index_entries (org_id, execution_id)
    SELECT a.org_id, a.id FROM attached a WHERE a.log_path NOT LIKE '%/'
    ON CONFLICT DO NOTHING
)
SELECT count(*) FROM attached;

-- name: StreamServiceExecutionLog :execrows
-- Points an active service run at its chunk prefix when its runner first asks
-- for chunk targets in stream mode. A service run is never dispatched, so it
-- can't get the prefix from MarkExecutionDispatched. Only fills a NULL (or
-- finds the prefix a concurrent request just set, so both succeed); the
-- terminal writes keep it through COALESCE, the late attach replaces it.
UPDATE executions
SET log_path = sqlc.arg(log_path)
WHERE org_id = sqlc.arg(org_id) AND id = sqlc.arg(id)
  AND service_instance IS NOT NULL
  AND status IN ('dispatched', 'running', 'stopping')
  AND (log_path IS NULL OR log_path = sqlc.arg(log_path));

-- name: ListActiveByConnection :many
-- Every execution still owned by a (now dead) connection. Used by the
-- runner-disconnect consumer to terminalize crashed/connection-lost.
-- runner_id is redundant with the connection (a connection belongs to one
-- runner) but load-bearing for cost: it lets idx_executions_runner_pending
-- seek straight to the live rows instead of scanning all history.
SELECT * FROM executions
WHERE org_id = sqlc.arg(org_id)
  AND runner_id = sqlc.arg(runner_id)
  AND runner_connection_id = sqlc.narg(runner_connection_id)
  AND status IN ('dispatched', 'running', 'stopping')
ORDER BY id ASC
LIMIT sqlc.arg('limit')::bigint;

-- name: AdoptExecutionsByFingerprint :execrows
-- A reconnecting daemon keeps running its executions: re-bind the active rows
-- its earlier connections own (same runner, same daemon fingerprint) to the
-- new connection, so the old connection's disconnect reconcile finds nothing
-- of them to crash and stops reach the live socket. runner_id lets
-- idx_executions_runner_pending seek straight to the runner's live rows.
UPDATE executions
SET runner_connection_id = sqlc.arg(connection_id),
    updated_at           = sqlc.arg(updated_at)
WHERE org_id = sqlc.arg(org_id)
  AND runner_id = sqlc.arg(runner_id)
  AND status IN ('dispatched', 'running', 'stopping')
  AND runner_connection_fingerprint = sqlc.arg(fingerprint)
  AND runner_connection_id <> sqlc.arg(connection_id);

-- name: ListAckExpired :many
-- Unacked dispatches + in-flight stops whose deadline has passed. Acked
-- rows are excluded because MarkExecutionAcked clears ack_deadline.
SELECT * FROM executions
WHERE org_id = sqlc.arg(org_id)
  AND ack_deadline IS NOT NULL
  AND ack_deadline <= sqlc.narg(ack_deadline)
  AND status IN ('dispatched', 'stopping')
ORDER BY ack_deadline ASC, id ASC
LIMIT sqlc.arg('limit')::bigint;

-- name: GetExecutionByID :one
SELECT * FROM executions WHERE org_id = $1 AND id = $2;

-- name: ListRunTasksByIDs :many
-- Task, task display name, runner, number and start of each listed run that is not
-- soft-deleted (ids_json is a JSON array of execution IDs): org-wide log
-- search checks and labels a batch of hits with one read.
SELECT e.id, e.task_id, e.runner_id, e.task_counter, e.started_at,
    task_display_name(t.org_id, t.runner_id, t.id, t.name, t.compose_service)::text AS task_name
FROM executions e
JOIN tasks t ON t.org_id = e.org_id AND t.id = e.task_id
WHERE e.org_id = sqlc.arg(org_id)::text AND e.deleted_at IS NULL
  AND e.id IN (SELECT jsonb_array_elements_text(sqlc.arg(ids_json)::text::jsonb));

-- name: ListPendingDue :many
-- A NULL dispatch_after means due now, so it sorts first. The ORDER BY
-- matches idx_executions_pending_due, which hands the rows over pre-sorted.
-- A disabled runner is paused: its pending rows wait, untouched, until it is
-- enabled again (WakeCandidates leaves them out too).
SELECT e.* FROM executions e
WHERE e.org_id = sqlc.arg(org_id)
  AND e.status = 'pending'
  AND (e.dispatch_after IS NULL OR e.dispatch_after <= sqlc.narg(dispatch_after))
  AND NOT EXISTS (SELECT 1 FROM runners r
                  WHERE r.org_id = e.org_id AND r.id = e.runner_id AND r.enabled = 0)
ORDER BY e.priority DESC, e.dispatch_after ASC NULLS FIRST, e.id ASC
LIMIT sqlc.arg('limit')::bigint;

-- name: ListRunningExpired :many
-- Covers dispatched too: an acked-but-never-started execution must not
-- outlive its overall deadline.
SELECT * FROM executions
WHERE org_id = sqlc.arg(org_id)
  AND status IN ('dispatched', 'running')
  AND expected_terminal_by IS NOT NULL
  AND expected_terminal_by <= sqlc.narg(expected_terminal_by)
ORDER BY expected_terminal_by ASC, id ASC
LIMIT sqlc.arg('limit')::bigint;

-- name: WakeCandidates :one
-- Every time-based duty of the scheduler worker for this org, in one round
-- trip (one DB request where five separate MINs used to be five). Each
-- column is -1 when that duty has no candidate. Each subquery keeps the WHERE
-- its index answers (pending_due, timeout_recon, ack_deadline, deleted - see
-- explain_test), so none of them reads history.
--   next_run_at       soonest enabled schedule tick
--   dispatch_after    soonest pending dispatch (NULL coalesces to 0 = now),
--                     disabled runners' rows left out as in ListPendingDue
--   run_timeout       soonest dispatched/running overall deadline
--   ack_deadline      soonest armed ack/stop deadline
--   oldest_deleted_at oldest trashed run or task (the worker adds the purge grace)
SELECT
    (SELECT COALESCE(MIN(next_run_at), -1) FROM schedules
     WHERE org_id = sqlc.arg(org_id)::text AND enabled = 1 AND next_run_at IS NOT NULL)::bigint AS next_run_at,
    (SELECT COALESCE(MIN(COALESCE(dispatch_after, 0)), -1) FROM executions
     WHERE org_id = sqlc.arg(org_id)::text AND status = 'pending'
       AND NOT EXISTS (SELECT 1 FROM runners r
                       WHERE r.org_id = executions.org_id AND r.id = executions.runner_id AND r.enabled = 0))::bigint AS dispatch_after,
    (SELECT COALESCE(MIN(expected_terminal_by), -1) FROM executions
     WHERE org_id = sqlc.arg(org_id)::text AND status IN ('dispatched', 'running') AND expected_terminal_by IS NOT NULL)::bigint AS run_timeout,
    (SELECT COALESCE(MIN(ack_deadline), -1) FROM executions
     WHERE org_id = sqlc.arg(org_id)::text AND ack_deadline IS NOT NULL AND status IN ('dispatched', 'stopping'))::bigint AS ack_deadline,
    (SELECT COALESCE(MIN(d), -1) FROM (
        SELECT MIN(deleted_at) AS d FROM executions
        WHERE org_id = sqlc.arg(org_id)::text AND deleted_at IS NOT NULL
        UNION ALL
        SELECT MIN(deleted_at) FROM tasks
        WHERE org_id = sqlc.arg(org_id)::text AND deleted_at IS NOT NULL
     ) trashed)::bigint AS oldest_deleted_at;

-- name: MarkPendingTerminal :execrows
-- Ends a row that never dispatched (skip on a full queue or concurrency
-- limit, a superseded retry). Guarded on status = 'pending' like every other
-- transition: a row a concurrent dispatch already claimed holds a slot and
-- may be running, so it must reach its terminal state through the guarded
-- terminal path instead. rows = 0 means the caller lost that race and must
-- emit nothing.
UPDATE executions
SET status      = sqlc.arg(status),
    finished_at = sqlc.arg(finished_at),
    end_reason  = sqlc.arg(end_reason),
    updated_at  = sqlc.arg(updated_at)
WHERE org_id = sqlc.arg(org_id) AND id = sqlc.arg(id) AND status = 'pending';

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

-- name: CountPendingByRunnerTask :one
-- runner_id lets this seek idx_executions_runner_pending and read only the
-- backlog, not the task's whole history.
SELECT COUNT(*) FROM executions
WHERE org_id = $1 AND runner_id = $2 AND task_id = $3 AND status = 'pending';

-- name: ActiveConcurrencyByRunner :many
-- Authoritative per-runner count of slot-holding executions, zero-filled for
-- EVERY runner that enforces a concurrency_limit (LEFT JOIN, not a plain
-- GROUP BY over executions). The worker's Sync is lower-only and blind to
-- any key absent from its input map, so a counter leaked to >0 (a Release
-- missed after the terminal UPDATE, by a bug or an early return) can only be
-- repaired
-- while the runner still has active rows; once the last one drains, a plain
-- GROUP BY would stop emitting that runner and the leak would ride out its
-- 2h TTL instead of being caught here. Runners with no limit are excluded:
-- TryClaim never enforces an unset limit, so a leaked counter there is
-- inert and not worth the zero-fill row. The correlated COUNT seeks
-- idx_executions_runner_pending on (runner_id, status), so it reads only the
-- active rows, never the runner's history. A service run ('v') holds no slot:
-- its daemon started it, never the dispatcher.
SELECT r.id AS runner_id,
       (
           SELECT COUNT(*) FROM executions e
           WHERE e.org_id = r.org_id
             AND e.runner_id = r.id
             AND e.status IN ('dispatched', 'running', 'stopping')
             AND e.triggered_by <> 'v'
       )::bigint AS n
FROM runners r
WHERE r.org_id = $1 AND r.concurrency_limit IS NOT NULL;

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
WHERE t.org_id = $1 AND t.concurrency_limit IS NOT NULL;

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

-- name: LatestExecutionByTask :many
-- Newest execution of each listed task (a task-list page; ids_json is a JSON
-- array of task IDs). One row per task that has at least one non-deleted
-- execution. Execution ids are ULIDs (monotonic by creation), so the highest
-- id is the most recently created run, matching how OldestPendingByRunnerTask
-- uses id ordering for chronology. Driving from tasks with a per-task
-- ORDER BY id DESC LIMIT 1 (LATERAL, so the planner cannot turn it into a
-- join over all executions) walks idx_executions_task backwards from each
-- task's newest row, so the read is O(tasks), not O(history).
SELECT e.task_id, e.id, e.status, e.created_at, e.started_at, e.finished_at, e.exit_code
FROM tasks t
CROSS JOIN LATERAL (
    SELECT e2.task_id, e2.id, e2.status, e2.created_at, e2.started_at, e2.finished_at, e2.exit_code
    FROM executions e2
    WHERE e2.org_id = t.org_id AND e2.task_id = t.id AND e2.deleted_at IS NULL
    ORDER BY e2.id DESC
    LIMIT 1
) e
WHERE t.org_id = sqlc.arg(org_id)::text
  AND t.id IN (SELECT jsonb_array_elements_text(sqlc.arg(ids_json)::text::jsonb));

-- name: OldestPendingByRunnerTask :one
-- Seeks idx_executions_runner_pending and sorts only the (queue-capped)
-- backlog.
SELECT * FROM executions
WHERE org_id = $1 AND runner_id = $2 AND task_id = $3 AND status = 'pending'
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

-- name: PreviousRunStatus :one
-- The status of the task's last run before the given one that ended in an
-- outcome (stopped and skipped runs have none), walking idx_executions_task
-- back from it: execution ids are ULIDs, ordered by creation.
SELECT status FROM executions
WHERE org_id = $1 AND task_id = $2 AND id < $3
  AND status IN ('ok', 'err', 'timeout', 'crashed')
ORDER BY id DESC
LIMIT 1;
