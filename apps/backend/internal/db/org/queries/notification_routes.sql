-- name: InsertNotificationRoute :one
INSERT INTO notification_routes (
    org_id, id, enabled, kinds, min_severity, task_glob, notifier_ids, created_at, updated_at, runner_ids
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10
)
RETURNING *;

-- name: UpdateNotificationRoute :one
UPDATE notification_routes
SET enabled = $1, kinds = $2, min_severity = $3, task_glob = $4, notifier_ids = $5, updated_at = $6, runner_ids = $9
WHERE org_id = $8 AND id = $7
RETURNING *;

-- name: GetNotificationRouteByID :one
SELECT * FROM notification_routes WHERE org_id = $1 AND id = $2;

-- name: ListNotificationRoutes :many
SELECT * FROM notification_routes WHERE org_id = $1 ORDER BY created_at ASC, id ASC;

-- name: DeleteNotificationRoute :execrows
DELETE FROM notification_routes WHERE org_id = $1 AND id = $2;

-- name: HasEnabledNotificationRoutes :one
-- Lets the scheduler skip raising notifications nothing would deliver.
SELECT (EXISTS(SELECT 1 FROM notification_routes WHERE org_id = $1 AND enabled = 1))::int::bigint AS has_routes;

-- name: HasEnabledRouteListingKind :one
-- Narrower gate for opt-in kinds (run.started): only a route that lists the
-- kind explicitly matches it, so an org whose routes are all catch-alls skips
-- the per-start reads and publish too. kinds is a JSON string array of
-- validated enum values (no quotes or escapes inside), so searching for the
-- quoted token is exact.
SELECT (EXISTS(
    SELECT 1 FROM notification_routes
    WHERE org_id = sqlc.arg(org_id) AND enabled = 1 AND strpos(kinds, '"' || sqlc.arg(kind)::text || '"') > 0
))::int::bigint AS has_routes;

-- name: ListNotificationRoutePage :many
-- One page of the org's notification routes in id order on the primary key: after
-- is the last id of the previous page ('' on the first).
SELECT * FROM notification_routes
WHERE org_id = sqlc.arg(org_id)::text AND id > sqlc.arg(after)::text
ORDER BY id
LIMIT sqlc.arg('limit')::bigint;

-- name: CountNotificationRoutes :one
-- The org's notification routes, counted up to limit.
SELECT count(*)::bigint FROM (
    SELECT 1 FROM notification_routes WHERE org_id = sqlc.arg(org_id)::text
    LIMIT sqlc.arg('limit')::bigint
) AS matched;
