-- A task's and a runner's own notifications, newest first, as their pages
-- list them (keyset on last_occurred_at, id like idx_notifications_inbox).
-- +goose NO TRANSACTION
-- +goose Up
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_notifications_task
    ON notifications (org_id, task_id, last_occurred_at DESC, id DESC);
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_notifications_runner
    ON notifications (org_id, runner_id, last_occurred_at DESC, id DESC);

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS idx_notifications_task;
DROP INDEX CONCURRENTLY IF EXISTS idx_notifications_runner;
