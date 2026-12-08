-- runner_id: a routing rule that only fires for one runner's events; '' is
-- every runner.
-- +goose Up
ALTER TABLE notification_routes ADD COLUMN runner_id TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE notification_routes DROP COLUMN runner_id;
