-- close_reason: why the station closed or lost the connection (the hub's
-- disconnect reason, such as client-goodbye or ping-timeout), so an offline
-- runner's page can say why. '' while open, or when unknown (closed by a
-- station that stopped with it open).
-- +goose Up
ALTER TABLE runner_connections ADD COLUMN close_reason TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE runner_connections DROP COLUMN close_reason;
