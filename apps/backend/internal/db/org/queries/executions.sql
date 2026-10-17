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
-- run numbers, nothing else). A connection runs one copy of each instance: a
-- new run while that instance's last one is still active records nothing,
-- so a daemon can't mint rows by sending fresh execution IDs. The daemon
-- reports the old run's end before starting the next one.
WITH counter AS (
    UPDATE tasks SET execution_counter = execution_counter + 1
    WHERE tasks.org_id = sqlc.arg(org_id) AND tasks.id = sqlc.arg(task_id)
      AND NOT EXISTS (SELECT 1 FROM executions e
                      WHERE e.org_id = sqlc.arg(org_id) AND e.id = sqlc.arg(id))
      AND NOT EXISTS (SELECT 1 FROM executions e
                      WHERE e.org_id = sqlc.arg(org_id) AND e.runner_id = sqlc.arg(runner_id)
                        AND e.status IN ('dispatched', 'running', 'stopping')
                        AND e.runner_connection_id = sqlc.arg(connection_id)
                        AND e.task_id = sqlc.arg(task_id)
                        AND e.service_instance = sqlc.arg(service_instance))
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
        updated_at   = $10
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
        updated_at   = $10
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
        updated_at = $6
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

