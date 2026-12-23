-- name: InsertTwoFactor :execrows
-- No row when it is already on. Code hashes are hex, so commas can join them.
INSERT INTO user_two_factor (user_id, secret, last_step, recovery_codes, created_at)
VALUES ($1, $2, $3, string_to_array(sqlc.arg(recovery_codes)::text, ','), $4)
ON CONFLICT (user_id) DO NOTHING;

-- name: GetTwoFactor :one
SELECT secret, last_step, cardinality(recovery_codes)::bigint AS recovery_codes_left
FROM user_two_factor WHERE user_id = $1;

-- name: UseTwoFactorStep :execrows
-- Spends a step; no row when it or a later one was used since it was read.
UPDATE user_two_factor SET last_step = $1 WHERE user_id = $2 AND last_step < $1;

-- name: UseRecoveryCode :execrows
-- Spends a recovery code; no row when it is wrong or was used.
UPDATE user_two_factor SET recovery_codes = array_remove(recovery_codes, sqlc.arg(code_hash)::text)
WHERE user_id = $1 AND sqlc.arg(code_hash)::text = ANY(recovery_codes);

-- name: ReplaceRecoveryCodes :execrows
UPDATE user_two_factor SET recovery_codes = string_to_array(sqlc.arg(recovery_codes)::text, ',') WHERE user_id = $1;

-- name: DeleteTwoFactor :execrows
DELETE FROM user_two_factor WHERE user_id = $1;
