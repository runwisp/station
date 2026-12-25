-- name: InsertUser :one
INSERT INTO users (
    id, name, email, image, password_hash, email_verified_at,
    created_at, updated_at, oidc_issuer, oidc_subject
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10
)
RETURNING *;

-- name: GetUserByID :one
SELECT * FROM users WHERE id = $1;

-- name: GetUserByEmail :one
SELECT * FROM users WHERE email = $1;

-- name: GetUserByOIDC :one
SELECT * FROM users WHERE oidc_issuer = $1 AND oidc_subject = $2;

-- name: LinkUserOIDC :exec
-- Records the provider identity on an account matched by email; the provider
-- vouched for the address, so an unverified one becomes verified.
UPDATE users SET oidc_issuer = $1, oidc_subject = $2,
    email_verified_at = COALESCE(email_verified_at, sqlc.arg(verified_at)::bigint), updated_at = sqlc.arg(verified_at)::bigint
WHERE id = $3;

-- name: SetUserOIDCCheckedAt :exec
-- When the provider last vouched for the user; NULL after it refused to.
UPDATE users SET oidc_checked_at = sqlc.narg(checked_at) WHERE id = sqlc.arg(id);

-- name: GetUserOIDCStanding :one
SELECT oidc_subject, oidc_checked_at FROM users WHERE id = $1;

-- name: UpdateUserPasswordHash :exec
-- A new password also drops a pending email change: whoever asked for it may
-- be who the password was changed to keep out.
UPDATE users SET password_hash = $1, updated_at = $2, pending_email = NULL, pending_email_expires_at = NULL
WHERE id = $3;

-- name: UpdateUserProfile :exec
UPDATE users SET name = $1, email = $2, image = $3, email_verified_at = $4, updated_at = $5
WHERE id = $6;

-- name: SetUserPendingEmail :exec
-- The address the account moves to once verified; NULLs cancel. Only while the
-- password is still the one the caller confirmed, so a change racing a
-- password reset is dropped with it.
UPDATE users SET pending_email = sqlc.narg(pending_email), pending_email_expires_at = sqlc.narg(expires_at)
WHERE id = sqlc.arg(id) AND password_hash IS NOT DISTINCT FROM sqlc.narg(password_hash)::text;

-- name: ApplyUserPendingEmail :execrows
-- Moves the account to its pending address, now proven. Changes nothing when
-- another address is pending by now.
UPDATE users SET email = sqlc.arg(email), email_verified_at = sqlc.arg(now)::bigint, updated_at = sqlc.arg(now)::bigint,
    image = sqlc.narg(image), pending_email = NULL, pending_email_expires_at = NULL
WHERE id = sqlc.arg(id) AND pending_email = sqlc.arg(email);

-- name: UpdateUserEmailVerified :exec
-- Only while the row still holds the proven address: an email change racing
-- the verify or reset request must not inherit the proof.
UPDATE users SET email_verified_at = $1, updated_at = $2 WHERE id = $3 AND email = $4;

-- name: CountUsers :one
SELECT COUNT(*) FROM users;

-- name: LockUserSignup :exec
-- Transaction-scoped advisory lock serializing user inserts that depend on
-- the user count (first-account bootstrap): each one recounts after taking
-- it, so two concurrent first signups can't both see an empty table.
SELECT pg_advisory_xact_lock(hashtext('platform.users.signup'));

-- name: DeleteUser :exec
-- Sessions go with the user (ON DELETE CASCADE); memberships and API tokens
-- must be deleted first.
DELETE FROM users WHERE id = $1;

-- name: SetUserLastActiveOrg :exec
UPDATE users SET last_active_org_id = $2 WHERE id = $1;

-- name: ListInstanceUserPage :many
-- One page of the users, for the operator, by sign-up time then id on
-- users_created_at_id_idx, after (after_at, after_id) (0 and '' on the
-- first page); q is a lower-case substring of the email or name ('' for
-- any). last_active_at is the newest session activity, 0 when the user has
-- no session left.
SELECT u.id, u.email, u.name, u.created_at, u.email_verified_at,
    COALESCE((SELECT max(s.updated_at) FROM sessions s WHERE s.user_id = u.id), 0)::bigint AS last_active_at
FROM users u
WHERE (sqlc.arg(q)::text = '' OR strpos(lower(u.email), sqlc.arg(q)::text) > 0 OR strpos(lower(u.name), sqlc.arg(q)::text) > 0)
  AND (u.created_at, u.id) > (sqlc.arg(after_at)::bigint, sqlc.arg(after_id)::text)
ORDER BY u.created_at, u.id
LIMIT sqlc.arg('limit')::bigint;

-- name: CountInstanceUsers :one
-- Users as in ListInstanceUserPage, counted up to limit.
SELECT count(*)::bigint FROM (
    SELECT 1 FROM users u
    WHERE (sqlc.arg(q)::text = '' OR strpos(lower(u.email), sqlc.arg(q)::text) > 0 OR strpos(lower(u.name), sqlc.arg(q)::text) > 0)
    LIMIT sqlc.arg('limit')::bigint
) AS matched;
