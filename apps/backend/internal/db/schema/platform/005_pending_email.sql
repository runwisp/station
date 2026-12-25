-- A new email address that waits for its verification link: the account keeps
-- email (sign-in, resets, invites) until the link proves pending_email. Both
-- columns are NULL when nothing is pending; past pending_email_expires_at the
-- link is dead and the change is off.
-- +goose Up
ALTER TABLE users ADD COLUMN pending_email TEXT, ADD COLUMN pending_email_expires_at BIGINT;

-- +goose Down
ALTER TABLE users DROP COLUMN pending_email, DROP COLUMN pending_email_expires_at;
