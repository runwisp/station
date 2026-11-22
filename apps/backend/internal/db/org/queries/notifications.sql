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
-- the activity timestamp, replace the (already-trimmed) occurrences ring, and
-- re-surface the row as unread (reads older than last_occurred_at no longer
-- count).
UPDATE notifications
SET count = count + 1,
    last_occurred_at = $1,
    occurrences = $2,
    title = $3,
    body = $4
WHERE org_id = $6 AND id = $5
RETURNING *;

-- name: DeleteNotificationRead :exec
DELETE FROM notification_reads WHERE org_id = $1 AND user_id = $2 AND notification_id = $3;

-- name: DeleteNotificationsBefore :exec
-- Inbox retention: runs on each new inbox row. New rows are rare (repeats
-- coalesce), so the scan of the org's rows stays cheap.
DELETE FROM notifications WHERE org_id = $1 AND last_occurred_at < $2;
