-- name: InsertVerification :one
INSERT INTO verifications (id, identifier, value, expires_at, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: GetVerificationByValue :one
SELECT * FROM verifications
WHERE identifier = $1 AND value = $2 AND expires_at > $3
LIMIT 1;

-- name: GetVerificationByValueHash :one
-- value holds the SHA-256 of the token (magiclink.TokenHash), never the token.
SELECT * FROM verifications
WHERE value = $1 AND expires_at > $2
LIMIT 1;

-- name: DeleteVerification :exec
DELETE FROM verifications WHERE id = $1;

-- name: DeleteExpiredVerifications :exec
DELETE FROM verifications WHERE expires_at <= $1;

-- name: GetLiveVerificationByIdentifier :one
SELECT * FROM verifications
WHERE identifier = $1 AND expires_at > $2
ORDER BY expires_at DESC
LIMIT 1;

-- name: DeleteVerificationsByIdentifier :exec
DELETE FROM verifications WHERE identifier = $1;
