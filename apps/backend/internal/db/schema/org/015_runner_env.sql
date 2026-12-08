-- env: the runner's variables, managed in Station, as a JSON object. Merged
-- under the env of each task whose env Station supplies (the task's own
-- variables win). NULL means none.
-- +goose Up
ALTER TABLE runners ADD COLUMN env TEXT;

-- +goose Down
ALTER TABLE runners DROP COLUMN env;
