-- log_first_line: the absolute line number the stored archive starts at; the
-- lines before it were rotated away on the runner (logOnFull drop_old). NULL
-- means 0. Appended last: the dynamic history filter
-- (org/repo/executions_filter.go) scans executions positionally.
-- +goose Up
ALTER TABLE executions ADD COLUMN log_first_line BIGINT;

-- +goose Down
ALTER TABLE executions DROP COLUMN log_first_line;
