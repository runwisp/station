-- name: MarkExecutionDispatched :execrows
-- pending -> dispatched. The daemon confirms with the dispatch's ok result before the
-- ack_deadline or the scheduler re-publishes / terminalizes. Returns rows
-- affected: 0 means a concurrent claimant already dispatched (or otherwise
-- moved) the row, so the caller must release its concurrency slot and NOT
-- publish the dispatch cmd. script is the task's command as the run starts,
-- which may have changed since the run was created. log_path is the chunk prefix of a streamed run
-- (logobject.ChunkPrefix), NULL otherwise. A late alert already due gives the
-- daemon a minute to report the start first.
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
    script                        = $9,
    alert_at                      = CASE WHEN alert_at IS NOT NULL THEN GREATEST(alert_at, $6::bigint + 60000) END,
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

-- name: MarkExecutionRunning :one
-- dispatched -> running on the daemon execution:update(running). For old
-- daemons that answer the dispatch late this doubles as the implicit ack.
-- runner_id (NULL: unchecked) scopes it like MarkExecutionAcked.
-- alert_at turns from the late alert into the run's run.long_running one: the
-- task's warn_after from now, by the station's clock as every deadline is.
-- None for a service's run, nor when the timeout ends the run first. No row
-- means the run wasn't dispatched (any more).
UPDATE executions
SET status          = 'running',
    started_at      = sqlc.arg(started_at),
    daemon_acked_at = COALESCE(daemon_acked_at, sqlc.arg(daemon_acked_at)),
    ack_deadline    = NULL,
    alert_at        = (SELECT sqlc.arg(updated_at)::bigint + t.warn_after FROM tasks t
                       WHERE t.org_id = executions.org_id AND t.id = executions.task_id
                         AND executions.service_instance IS NULL AND t.warn_after > 0
                         AND (COALESCE(t.timeout, 0) = 0 OR t.warn_after < t.timeout)),
    updated_at      = sqlc.arg(updated_at)
WHERE executions.org_id = sqlc.arg(org_id) AND executions.id = sqlc.arg(id) AND executions.status = 'dispatched'
  AND (sqlc.narg(runner_id)::text IS NULL OR executions.runner_id = sqlc.narg(runner_id))
RETURNING alert_at;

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
        memory_kib_seconds = $15,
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
        memory_kib_seconds = $15,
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
        memory_kib_seconds = COALESCE(memory_kib_seconds, $11),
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
