-- name: InsertNotifier :one
INSERT INTO notifiers (
    org_id, id, type, enabled, display_name, config, secret_enc, created_at, updated_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9
)
RETURNING *;

-- name: UpdateNotifier :one
UPDATE notifiers
SET type = $1, enabled = $2, display_name = $3, config = $4, secret_enc = $5, updated_at = $6
WHERE org_id = $8 AND id = $7
RETURNING *;

-- name: GetNotifierByID :one
SELECT * FROM notifiers WHERE org_id = $1 AND id = $2;

-- name: ListNotifiers :many
SELECT * FROM notifiers WHERE org_id = $1 ORDER BY id ASC;

-- name: DeleteNotifier :execrows
DELETE FROM notifiers WHERE org_id = $1 AND id = $2;

-- name: RecordNotifierDelivered :exec
UPDATE notifiers SET last_ok_at = $3 WHERE org_id = $1 AND id = $2;

-- name: RecordNotifierFailed :exec
UPDATE notifiers SET last_error_at = $3, last_error = $4 WHERE org_id = $1 AND id = $2;

-- name: ListNotifierPage :many
-- One page of the org's notifiers in id order on the primary key: after
-- is the last id of the previous page ('' on the first).
SELECT * FROM notifiers
WHERE org_id = sqlc.arg(org_id)::text AND id > sqlc.arg(after)::text
ORDER BY id
LIMIT sqlc.arg('limit')::bigint;

-- name: CountNotifiers :one
-- The org's notifiers, counted up to limit.
SELECT count(*)::bigint FROM (
    SELECT 1 FROM notifiers WHERE org_id = sqlc.arg(org_id)::text
    LIMIT sqlc.arg('limit')::bigint
) AS matched;
