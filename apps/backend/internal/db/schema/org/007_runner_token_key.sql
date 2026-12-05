-- token_key: the token key K = HMAC-SHA256(token, "runwisp.v1 psk") the
-- daemon handshake authenticates with, sealed with the runner-key secretbox.
-- Tokens minted before it can't authenticate, so they go.
-- +goose Up
DELETE FROM runner_tokens;
-- migration-safety: allow the table is empty after the DELETE above
ALTER TABLE runner_tokens ADD COLUMN token_key TEXT NOT NULL;

-- +goose Down
ALTER TABLE runner_tokens DROP COLUMN token_key;
