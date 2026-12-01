-- manual_trigger: 0 for a runner task whose runwisp.toml sets
-- manual_trigger = false: the station refuses runs started by hand and
-- service control for it. 1 for every other task.
-- +goose Up
ALTER TABLE tasks ADD COLUMN manual_trigger BIGINT NOT NULL DEFAULT 1;

-- +goose Down
ALTER TABLE tasks DROP COLUMN manual_trigger;
