-- name: GetInstallationID :one
SELECT id FROM installation WHERE singleton = 1;

-- name: InsertInstallationID :exec
INSERT INTO installation (singleton, id) VALUES (1, $1)
ON CONFLICT (singleton) DO NOTHING;

-- name: GetDashURL :one
SELECT dash_url FROM installation WHERE singleton = 1;

-- name: SetDashURL :exec
INSERT INTO installation (singleton, id, dash_url) VALUES (1, $1, $2)
ON CONFLICT (singleton) DO UPDATE SET dash_url = EXCLUDED.dash_url;

-- name: GetInstallationOperator :one
SELECT operator_user_id FROM installation WHERE singleton = 1;

-- name: ClaimInstallationOperator :exec
INSERT INTO installation (singleton, id, operator_user_id) VALUES (1, $1, $2)
ON CONFLICT (singleton) DO UPDATE SET operator_user_id = EXCLUDED.operator_user_id
WHERE installation.operator_user_id IS NULL;

-- name: SetInstallationOperator :exec
INSERT INTO installation (singleton, id, operator_user_id) VALUES (1, $1, $2)
ON CONFLICT (singleton) DO UPDATE SET operator_user_id = EXCLUDED.operator_user_id;
