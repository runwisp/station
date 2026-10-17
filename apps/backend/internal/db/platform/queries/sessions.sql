-- Session queries for the platform-DB SessionStore
-- (internal/auth/session.DBStore). The table is from 001_initial.sql;
-- `id` and `token` both hold the v2 token's
-- SHA-256 digest (the raw token is never persisted), and `updated_at` doubles
-- as the sliding "last seen" timestamp.

-- name: InsertSession :exec
INSERT INTO sessions (
    id, token, user_id, active_org_id, permissions, ip_address, user_agent,
    created_at, updated_at, expires_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10);

-- name: EvictSessionsOverCap :exec
DELETE FROM sessions
WHERE sessions.user_id = sqlc.arg(user_id)
  AND sessions.id NOT IN (
    SELECT keep.id FROM sessions AS keep WHERE keep.user_id = sqlc.arg(user_id)
    ORDER BY keep.created_at DESC, keep.id DESC LIMIT sqlc.arg('limit')::bigint
  );

-- GetSession is :many (not :one) so a miss returns an empty slice rather than
-- sql.ErrNoRows -- the auth/session package is fenced from importing
-- database/sql, so it cannot test for that sentinel. The PK guarantees 0-or-1 rows.

-- name: GetSession :many
-- active_org_deleted reports that the active org was deleted, so the
-- session's cached permissions stop admitting requests for it.
SELECT s.id, s.user_id, s.active_org_id, s.permissions, s.ip_address, s.user_agent,
       s.created_at, s.updated_at, s.expires_at, s.oidc_revalidate_at,
       (o.id IS NOT NULL)::boolean AS active_org_deleted
FROM sessions s
LEFT JOIN organizations o ON o.id = s.active_org_id AND o.status IN ('deleting', 'deleted')
WHERE s.id = $1 AND s.user_id = $2;

-- name: GetSessionOIDC :many
SELECT oidc_refresh_token, oidc_revalidate_at FROM sessions WHERE id = $1 AND user_id = $2;

-- name: SetSessionOIDC :exec
UPDATE sessions SET oidc_refresh_token = $1, oidc_revalidate_at = $2 WHERE id = $3 AND user_id = $4;

-- name: TouchSession :exec
UPDATE sessions SET updated_at = $1, expires_at = $2 WHERE id = $3 AND user_id = $4;

-- name: DeleteSession :exec
DELETE FROM sessions WHERE id = $1 AND user_id = $2;

-- name: DeleteSessionsForUser :exec
DELETE FROM sessions WHERE user_id = $1;

-- name: RefreshSessionPermissions :exec
UPDATE sessions SET permissions = $1 WHERE user_id = $2;

-- name: RefreshSessionPermissionsForOrg :exec
UPDATE sessions SET permissions = $1 WHERE user_id = $2 AND active_org_id = $3;

-- name: ClearSessionActiveOrg :exec
-- Drops orgID as the active org of userID's sessions, with the permissions
-- cached for it, once the user is no longer a member there. '' and not NULL:
-- the session store writes an empty active org as ''.
UPDATE sessions SET active_org_id = '', permissions = NULL WHERE user_id = $1 AND active_org_id = $2;

-- name: UpdateSessionActiveOrg :exec
UPDATE sessions SET active_org_id = $1, permissions = $2 WHERE id = $3 AND user_id = $4;

-- name: DeleteExpiredSessions :exec
-- Runs on each sign-in; the table is bounded by users x the per-user cap.
DELETE FROM sessions WHERE expires_at < $1;
