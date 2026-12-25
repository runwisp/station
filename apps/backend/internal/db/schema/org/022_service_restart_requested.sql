-- tasks.restart_requested_at: when a service was last asked to restart, NULL
-- since its last start or stop. A daemon that was away then restarts it when
-- it reconnects (MissedServiceRestarts).
-- +goose Up
ALTER TABLE tasks ADD COLUMN restart_requested_at BIGINT;

-- +goose Down
ALTER TABLE tasks DROP COLUMN restart_requested_at;
