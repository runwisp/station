-- Ping keys became opaque (rwping_<base62 of org and secret>), and the
-- station no longer reads the old rwping_<org>_<secret> form, so keys minted
-- before it go. The next look at the ping key makes a new one.
-- +goose Up
UPDATE org_settings SET ping_key = NULL, ping_key_old = NULL, ping_key_old_until = NULL
WHERE ping_key IS NOT NULL;

-- +goose Down
SELECT 1;
