-- Runner tokens became opaque (rwrun_<base62 of org and secret>), and
-- daemons no longer read the old rwrun_<org>.<runner>.<secret> form, so
-- tokens minted before it go.
-- +goose Up
DELETE FROM runner_tokens;

-- +goose Down
SELECT 1;
