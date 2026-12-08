-- runner_ids: the runners a routing rule fires for, a JSON string array like
-- kinds; '[]' is every runner.
-- +goose Up
ALTER TABLE notification_routes ADD COLUMN runner_ids TEXT NOT NULL DEFAULT '[]';

-- +goose Down
ALTER TABLE notification_routes DROP COLUMN runner_ids;
