-- signal: the name of the signal that killed a finished run's process, as its
-- daemon reports it (SIGKILL, or SIG<number> when unnamed; exit_code is then
-- NULL); NULL when it exited on its own, never started, or the daemon didn't
-- say. It replaces 002's number column: dropping and adding is metadata only
-- (a type change rewrites the table), loses only numbers stored before any
-- release, and keeps the column last, which the dynamic history filter
-- (org/repo/executions_filter.go) needs as it scans executions positionally.
-- +goose Up
ALTER TABLE executions DROP COLUMN signal;
ALTER TABLE executions ADD COLUMN signal TEXT;

-- +goose Down
ALTER TABLE executions DROP COLUMN signal;
ALTER TABLE executions ADD COLUMN signal BIGINT;
