-- The runs still to alert about (see 020), soonest first: only active ones, so
-- it stays small however long the history.
-- +goose NO TRANSACTION
-- +goose Up
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_executions_alert_at
    ON executions (org_id, alert_at)
    WHERE alert_at IS NOT NULL AND status IN ('pending', 'dispatched', 'running');

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS idx_executions_alert_at;
