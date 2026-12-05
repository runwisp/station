-- name: InsertRunnerToken :one
INSERT INTO runner_tokens (
    org_id, hash, runner_id, hint, created_at, last_used_at, expires_at, created_by, token_key
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9
)
RETURNING *;

-- name: GetRunnerTokenByHash :one
SELECT * FROM runner_tokens WHERE org_id = $1 AND hash = $2;

-- name: ListRunnerTokenExpiries :many
-- Per listed runner (ids_json is a JSON array of runner ids), when its first
-- token still valid at expires_at expires.
SELECT runner_id, MIN(expires_at)::bigint AS expires_at FROM runner_tokens
WHERE org_id = sqlc.arg(org_id)::text
  AND runner_id IN (SELECT jsonb_array_elements_text(sqlc.arg(ids_json)::text::jsonb))
  AND expires_at > sqlc.arg(expires_at)::bigint
GROUP BY runner_id;

-- name: ListRunnerTokensByRunnerID :many
SELECT * FROM runner_tokens
WHERE org_id = $1 AND runner_id = $2
ORDER BY created_at DESC, hash ASC;

-- name: DeleteRunnerToken :execrows
DELETE FROM runner_tokens WHERE org_id = $1 AND hash = $2 AND runner_id = $3;

-- name: TouchRunnerTokenLastUsedAt :exec
UPDATE runner_tokens
SET last_used_at = $1
WHERE org_id = $2 AND hash = $3 AND runner_id = $4;

-- name: ListRunnerTokenPage :many
-- One page of the runner's tokens, newest first, on
-- idx_runner_tokens_runner_created: the page after the token (after_created,
-- after_hash); the first page passes a bound above every row.
SELECT * FROM runner_tokens
WHERE org_id = sqlc.arg(org_id)::text AND runner_id = sqlc.arg(runner_id)::text
  AND (created_at, hash) < (sqlc.arg(after_created)::bigint, sqlc.arg(after_hash)::text)
ORDER BY created_at DESC, hash DESC
LIMIT sqlc.arg('limit')::bigint;

-- name: CountRunnerTokens :one
-- The runner's tokens (live_after = 0) or those unexpired at live_after,
-- counted up to limit.
SELECT count(*)::bigint FROM (
    SELECT 1 FROM runner_tokens
    WHERE org_id = sqlc.arg(org_id)::text AND runner_id = sqlc.arg(runner_id)::text
      AND expires_at > sqlc.arg(live_after)::bigint
    LIMIT sqlc.arg('limit')::bigint
) AS matched;

-- name: DeleteExpiredRunnerTokens :exec
-- Drops the runner's tokens expired at now: they no longer authenticate.
DELETE FROM runner_tokens
WHERE org_id = sqlc.arg(org_id)::text AND runner_id = sqlc.arg(runner_id)::text
  AND expires_at <= sqlc.arg(now)::bigint;

-- name: DeleteOtherRunnerTokens :many
-- Revokes every token of the runner but keep; returns the hash and expiry
-- of each, so the caller can cut the still-valid ones off.
DELETE FROM runner_tokens
WHERE org_id = sqlc.arg(org_id)::text AND runner_id = sqlc.arg(runner_id)::text
  AND hash <> sqlc.arg(keep)::text
RETURNING hash, expires_at;
