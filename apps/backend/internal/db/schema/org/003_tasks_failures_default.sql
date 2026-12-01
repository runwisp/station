-- tasks.failures: NULL is now the default policy and '[]' means no end counts
-- as failed (runwisp.toml `failures = []`). Before, '[]' meant the default too
-- (the dashboard saved it for "Built-in rules"), so the rows holding it move
-- to NULL to keep classifying their runs as they did. Touches only those rows.
-- +goose Up
UPDATE tasks SET failures = NULL WHERE failures = '[]';
