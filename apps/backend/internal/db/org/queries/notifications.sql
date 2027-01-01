-- name: InsertNotification :one
INSERT INTO notifications (
    org_id, id, fingerprint, kind, severity, task_name, task_id, execution_id,
    title, body, count, occurrences, created_at, last_occurred_at, runner_id
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15
)
RETURNING *;

-- name: GetNotificationByID :one
SELECT * FROM notifications WHERE org_id = $1 AND id = $2;

-- name: GetLatestNotificationByFingerprint :one
SELECT * FROM notifications
WHERE org_id = $1 AND fingerprint = $2
ORDER BY last_occurred_at DESC, id DESC
LIMIT 1;

-- name: CoalesceNotification :one
-- Fold a repeat occurrence into an existing inbox row: bump the count, refresh
-- the activity timestamp, replace the (already-trimmed) occurrences ring, make
-- the row about the newest occurrence (its text and the task and run it opens),
-- and re-surface it as unread (reads older than last_occurred_at no longer
-- count).
UPDATE notifications
SET count = count + 1,
    last_occurred_at = $1,
    occurrences = $2,
    title = $3,
    body = $4,
    task_name = $5,
    task_id = $6,
    execution_id = $7,
    runner_id = $8
WHERE org_id = $9 AND id = $10
RETURNING *;

-- name: MarkNotificationUnread :exec
-- Unread is a read_at of -1 rather than no row, so it also overrides a
-- resolve (see readAtExpr in notifications_inbox.go).
INSERT INTO notification_reads (org_id, user_id, notification_id, read_at)
VALUES ($1, $2, $3, -1)
ON CONFLICT (org_id, user_id, notification_id) DO UPDATE SET read_at = -1;

-- name: ResolveNotifications :exec
-- An all-clear marks the open rows of the listed kinds about its task (a row
-- without a task id: its runner's, by task name) read for everyone, until
-- they repeat. A row a repeat re-opened since an earlier resolve is open.
UPDATE notifications
SET resolved_at = sqlc.arg(resolved_at)::bigint
WHERE org_id = sqlc.arg(org_id)::text
  AND kind IN (SELECT jsonb_array_elements_text(sqlc.arg(kinds_json)::text::jsonb))
  AND task_id = sqlc.arg(task_id)::text
  AND (sqlc.arg(task_id)::text <> ''
       OR (runner_id = sqlc.arg(runner_id)::text AND task_name = sqlc.arg(task_name)::text))
  AND (resolved_at IS NULL OR resolved_at < last_occurred_at);

-- name: DeleteNotificationsBefore :exec
-- Inbox retention: runs on each new inbox row. New rows are rare (repeats
-- coalesce), so the scan of the org's rows stays cheap.
DELETE FROM notifications WHERE org_id = $1 AND last_occurred_at < $2;

-- name: ListNotificationMutes :many
SELECT target_kind, target_id FROM notification_mutes
WHERE org_id = $1 ORDER BY target_kind, target_id;

-- name: InsertNotificationMute :exec
INSERT INTO notification_mutes (org_id, target_kind, target_id, created_at)
VALUES ($1, $2, $3, $4)
ON CONFLICT (org_id, target_kind, target_id) DO NOTHING;

-- name: DeleteNotificationMute :exec
DELETE FROM notification_mutes
WHERE org_id = $1 AND target_kind = $2 AND target_id = $3;

-- name: IsNotificationMuted :one
-- Whether the event's task or its runner has notifications off; an empty ID
-- matches nothing.
SELECT EXISTS (
    SELECT 1 FROM notification_mutes
    WHERE org_id = sqlc.arg(org_id)::text
      AND ((target_kind = 'task' AND target_id = sqlc.arg(task_id)::text AND sqlc.arg(task_id)::text <> '')
        OR (target_kind = 'runner' AND target_id = sqlc.arg(runner_id)::text AND sqlc.arg(runner_id)::text <> ''))
)::boolean AS muted;
