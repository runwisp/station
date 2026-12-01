-- signal: the signal number that killed a finished run's process, as its
-- daemon reports it (exit_code is then NULL); NULL when it exited on its own,
-- never started, or the daemon didn't say. Appended last: the dynamic history
-- filter (org/repo/executions_filter.go) scans executions positionally.
-- +goose Up
ALTER TABLE executions ADD COLUMN signal BIGINT;

-- +goose Down
ALTER TABLE executions DROP COLUMN signal;
