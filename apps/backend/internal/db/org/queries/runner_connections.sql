-- name: ListRunnerConnectionsByRunnerID :many
-- Newest 50 audit rows: the table gains a row per reconnect and is never
-- pruned, so an unbounded read grows with the runner's age. The open rows
-- the dashboard counts are the newest ones in practice; only a cluster node
-- that stays connected through 50+ newer reconnects of its siblings falls
-- out of the window (live presence comes from the registry, not this list).
SELECT * FROM runner_connections
WHERE org_id = $1 AND runner_id = $2
ORDER BY connected_at DESC, id DESC
LIMIT 50;

-- name: InsertRunnerConnection :exec
INSERT INTO runner_connections (
    org_id, id, runner_id, fingerprint, agent_version, ip,
    capabilities, concurrency_limit, connected_at, last_heartbeat
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10
);

-- name: MarkRunnerConnectionDisconnected :exec
UPDATE runner_connections
SET disconnected_at = $1, close_reason = $4
WHERE org_id = $2 AND id = $3;

-- name: PruneRunnerConnections :exec
-- Runs after each insert: drops closed rows beyond the newest 50 per runner,
-- the window ListRunnerConnectionsByRunnerID shows. Open rows stay.
DELETE FROM runner_connections
WHERE runner_connections.org_id = sqlc.arg(org_id)
  AND runner_connections.runner_id = sqlc.arg(runner_id)
  AND runner_connections.disconnected_at IS NOT NULL
  AND runner_connections.id NOT IN (
    SELECT keep.id FROM runner_connections AS keep
    WHERE keep.org_id = sqlc.arg(org_id) AND keep.runner_id = sqlc.arg(runner_id)
    ORDER BY keep.connected_at DESC, keep.id ASC LIMIT 50
  );

-- name: ListOpenRunnerConnections :many
-- Connections opened before the given instant (the org's first scheduler
-- cycle in this process) that may never have been reconciled: never closed
-- (the process that had them stopped without closing them), or closed but still
-- owning active executions (closed before their disconnect grace ran out).
-- Read once per org per process; the table keeps at most 50 closed rows per
-- runner, and the EXISTS seeks idx_executions_runner_pending.
SELECT rc.* FROM runner_connections rc
WHERE rc.org_id = sqlc.arg(org_id)
  AND rc.connected_at < sqlc.arg(before)
  AND (rc.disconnected_at IS NULL OR EXISTS (
      SELECT 1 FROM executions e
      WHERE e.org_id = rc.org_id
        AND e.runner_id = rc.runner_id
        AND e.status IN ('dispatched', 'running', 'stopping')
        AND e.runner_connection_id = rc.id))
ORDER BY rc.connected_at, rc.id;

-- name: ListUnalertedClosedRunnerConnections :many
-- Each runner's last connection when it closed in [since, before) and no
-- connection of the runner is open or closed later, unless a runner.offline
-- inbox row for the runner is at or after the close. A restart inside the
-- disconnect grace loses the in-memory grace timer, so such a runner may never
-- have been alerted. Read once per org per process.
SELECT rc.* FROM runner_connections rc
WHERE rc.org_id = sqlc.arg(org_id)
  AND rc.disconnected_at >= sqlc.arg(since)
  AND rc.disconnected_at < sqlc.arg(before)
  AND NOT EXISTS (
      SELECT 1 FROM runner_connections o
      WHERE o.org_id = rc.org_id AND o.runner_id = rc.runner_id AND o.id <> rc.id
        AND (o.disconnected_at IS NULL OR o.disconnected_at > rc.disconnected_at
             OR (o.disconnected_at = rc.disconnected_at AND o.id > rc.id)))
  AND NOT EXISTS (
      SELECT 1 FROM notifications n
      WHERE n.org_id = rc.org_id AND n.runner_id = rc.runner_id
        AND n.kind = 'runner.offline' AND n.last_occurred_at >= rc.disconnected_at)
ORDER BY rc.disconnected_at, rc.id;

-- name: ListRunnerConnectionPage :many
-- One page of the runner's connection history, newest first: the page after
-- the row (after_at, after_id); the first page passes a bound above every
-- row. open_only keeps the rows still open, on the partial
-- idx_runner_connections_open; the rest walk idx_runner_connections_runner_at.
SELECT * FROM runner_connections
WHERE org_id = sqlc.arg(org_id)::text AND runner_id = sqlc.arg(runner_id)::text
  AND (NOT sqlc.arg(open_only)::bool OR disconnected_at IS NULL)
  AND (connected_at, id) < (sqlc.arg(after_at)::bigint, sqlc.arg(after_id)::text)
ORDER BY connected_at DESC, id DESC
LIMIT sqlc.arg('limit')::bigint;

-- name: CountRunnerConnections :one
-- The runner's connections (open_only: the open ones), counted up to limit.
SELECT count(*)::bigint FROM (
    SELECT 1 FROM runner_connections
    WHERE org_id = sqlc.arg(org_id)::text AND runner_id = sqlc.arg(runner_id)::text
      AND (NOT sqlc.arg(open_only)::bool OR disconnected_at IS NULL)
    LIMIT sqlc.arg('limit')::bigint
) AS matched;
