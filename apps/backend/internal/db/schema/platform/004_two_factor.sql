-- Two-factor sign-in: a row for each user who turned it on.
-- secret: the authenticator app's secret, sealed with a key derived from the
-- auth secret (config.TwoFactorBox).
-- last_step: the newest 30-second step whose code was used; only later ones
-- are accepted, so no code works twice.
-- recovery_codes: SHA-256 (hex) of the unused recovery codes.
-- +goose Up
CREATE TABLE user_two_factor (
    user_id TEXT PRIMARY KEY NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    secret TEXT NOT NULL,
    last_step BIGINT NOT NULL,
    recovery_codes TEXT[] NOT NULL,
    created_at BIGINT NOT NULL
);

-- +goose Down
DROP TABLE user_two_factor;
