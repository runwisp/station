-- token_key: the token key K = HMAC-SHA256(token, "runwisp.v1 psk") the
-- daemon handshake authenticates with, sealed with the runner-key secretbox.
-- NULL for tokens minted before the handshake: they no longer authenticate.
-- +goose Up
ALTER TABLE runner_tokens ADD COLUMN token_key TEXT;

-- +goose Down
ALTER TABLE runner_tokens DROP COLUMN token_key;
