-- name: InsertAPIToken :one
INSERT INTO api_tokens (
    id, org_id, name, hash, hint, created_by, permissions, created_at, expires_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
RETURNING *;

-- name: ListAPITokenPage :many
-- One page of the org's tokens, newest (highest ULID) first, on
-- api_tokens_org_id_id_idx: after is the last id of the previous page ('' on
-- the first).
SELECT * FROM api_tokens
WHERE org_id = sqlc.arg(org_id)::text
  AND (sqlc.arg(after)::text = '' OR id < sqlc.arg(after)::text)
ORDER BY id DESC
LIMIT sqlc.arg('limit')::bigint;

-- name: CountAPITokens :one
-- The org's tokens, counted up to limit.
SELECT count(*)::bigint FROM (
    SELECT 1 FROM api_tokens WHERE org_id = sqlc.arg(org_id)::text
    LIMIT sqlc.arg('limit')::bigint
) AS matched;

-- name: CountLiveAPITokens :one
-- The org's tokens not expired at now, counted up to limit.
SELECT count(*)::bigint FROM (
    SELECT 1 FROM api_tokens
    WHERE org_id = sqlc.arg(org_id)::text
      AND (expires_at IS NULL OR expires_at > sqlc.arg(now)::bigint)
    LIMIT sqlc.arg('limit')::bigint
) AS live;

-- name: DeleteExpiredAPITokens :exec
-- Drops the org's tokens expired at now: they no longer authenticate.
DELETE FROM api_tokens
WHERE org_id = sqlc.arg(org_id)::text AND expires_at <= sqlc.arg(now)::bigint;

-- name: ListAPITokensByCreator :many
SELECT * FROM api_tokens WHERE org_id = $1 AND created_by = $2 ORDER BY id;

-- name: GetAPIToken :one
SELECT * FROM api_tokens WHERE org_id = $1 AND id = $2;

-- name: GetAPITokenByHash :one
SELECT * FROM api_tokens WHERE hash = $1;

-- name: TouchAPITokenLastUsed :exec
UPDATE api_tokens SET last_used_at = $1 WHERE id = $2;

-- name: DeleteAPIToken :execrows
DELETE FROM api_tokens WHERE id = $1 AND org_id = $2;

-- name: DeleteAPITokensByCreator :exec
DELETE FROM api_tokens WHERE org_id = $1 AND created_by = $2;

-- name: DeleteAPITokensByCreatorAll :exec
-- A password set or change revokes every API token the user created, in every
-- org: a recovery step must not leave a credential the compromise produced.
DELETE FROM api_tokens WHERE created_by = $1;

-- name: DeleteAPITokensByOrg :exec
DELETE FROM api_tokens WHERE org_id = $1;
