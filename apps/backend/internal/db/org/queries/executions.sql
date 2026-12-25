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
    updated_at, task_counter, triggered_by_user_id, alert_at
)
SELECT sqlc.arg(org_id), sqlc.arg(id), sqlc.arg(task_id), sqlc.narg(schedule_id), sqlc.arg(runner_id), 'pending',
    sqlc.narg(script), sqlc.narg(input_values), sqlc.narg(retry_of_execution_id),
    sqlc.arg(retry_attempt), sqlc.narg(dispatch_after), sqlc.arg(priority),
    sqlc.arg(triggered_by), sqlc.narg(triggered_by_execution_id),
    sqlc.narg(idempotency_key), sqlc.arg(created_at), sqlc.arg(updated_at),
    counter.execution_counter, sqlc.narg(triggered_by_user_id), sqlc.narg(alert_at)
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

-- name: ClaimDueAlerts :many
-- Takes the active runs whose alert is due, soonest first, and clears their
-- alert_at in the same statement, so each alerts once whatever restarts or
-- overlaps. A disabled runner's pending rows are paused (see ListPendingDue)
-- and stay. The outer WHERE repeats the due check for a row that started
-- meanwhile and now carries its run.long_running deadline.
UPDATE executions
SET alert_at = NULL
WHERE executions.org_id = sqlc.arg(org_id)::text
  AND executions.id IN (
    SELECT e.id FROM executions e
    WHERE e.org_id = sqlc.arg(org_id)::text
      AND e.status IN ('pending', 'dispatched', 'running')
      AND e.alert_at IS NOT NULL
      AND e.alert_at <= sqlc.arg(now)::bigint
      AND NOT (e.status = 'pending' AND EXISTS (
          SELECT 1 FROM runners r
          WHERE r.org_id = e.org_id AND r.id = e.runner_id AND r.enabled = 0))
    ORDER BY e.alert_at ASC
    LIMIT sqlc.arg('limit')::bigint)
  AND executions.status IN ('pending', 'dispatched', 'running')
  AND executions.alert_at <= sqlc.arg(now)::bigint
RETURNING *;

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
--   checkin_due       soonest check-in deadline (idx_checkin_hosts_due)
--   alert_at          soonest late or long-running alert, rows as in ClaimDueAlerts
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
     ) trashed)::bigint AS oldest_deleted_at,
    (SELECT COALESCE(MIN(due_at), -1) FROM checkin_hosts
     WHERE org_id = sqlc.arg(org_id)::text AND due_at IS NOT NULL)::bigint AS checkin_due,
    (SELECT COALESCE(MIN(alert_at), -1) FROM executions
     WHERE org_id = sqlc.arg(org_id)::text AND alert_at IS NOT NULL AND status IN ('pending', 'dispatched', 'running')
       AND NOT (status = 'pending' AND EXISTS (
           SELECT 1 FROM runners r
           WHERE r.org_id = executions.org_id AND r.id = executions.runner_id AND r.enabled = 0)))::bigint AS alert_at;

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

-- name: PreviousRunStatus :one
-- The status of the task's last run before the given one that ended in an
-- outcome (stopped and skipped runs have none), walking idx_executions_task
-- back from it: execution ids are ULIDs, ordered by creation.
SELECT status FROM executions
WHERE org_id = $1 AND task_id = $2 AND id < $3
  AND status IN ('ok', 'err', 'timeout', 'crashed')
ORDER BY id DESC
LIMIT 1;

-- name: ExecutionIDByIdempotencyKey :one
-- Seeks uq_executions_idempotency.
SELECT id FROM executions
WHERE org_id = $1 AND task_id = $2 AND idempotency_key = $3;
