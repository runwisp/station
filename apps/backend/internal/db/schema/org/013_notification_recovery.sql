-- resolved_at: when an all-clear (run.recovered, service.recovered,
-- runner.online) resolved the row. It then reads as read for everyone until
-- it repeats. A rule still about exactly the Failures gains the all-clears,
-- in either order the station or the dashboard saved it in.
-- +goose Up
ALTER TABLE notifications ADD COLUMN resolved_at BIGINT;

UPDATE notification_routes
SET kinds = '["run.failed","run.timeout","run.crashed","run.missed","run.queue_full","run.recovered","runner.offline","runner.online","runner.token_expiring","service.fatal","service.degraded","service.recovered"]'
WHERE kinds IN (
    '["run.failed","run.timeout","run.crashed","run.missed","run.queue_full","runner.offline","runner.token_expiring","service.fatal","service.degraded"]',
    '["run.failed","run.timeout","run.crashed","run.missed","run.queue_full","service.fatal","service.degraded","runner.offline","runner.token_expiring"]'
);

-- +goose Down
UPDATE notification_routes
SET kinds = '["run.failed","run.timeout","run.crashed","run.missed","run.queue_full","runner.offline","runner.token_expiring","service.fatal","service.degraded"]'
WHERE kinds = '["run.failed","run.timeout","run.crashed","run.missed","run.queue_full","run.recovered","runner.offline","runner.online","runner.token_expiring","service.fatal","service.degraded","service.recovered"]';

ALTER TABLE notifications DROP COLUMN resolved_at;
