-- The default rule now sends every failure, missed runs and runs skipped on a
-- full queue included. A rule still exactly as an org was given it moves to
-- the new set (the dashboard shows it as "anything fails"); an edited one is
-- left alone.
-- +goose Up
UPDATE notification_routes
SET kinds = '["run.failed","run.timeout","run.crashed","run.missed","run.queue_full","runner.offline","runner.token_expiring","service.fatal","service.degraded"]'
WHERE kinds = '["run.failed","run.timeout","run.crashed","runner.offline","runner.token_expiring","service.fatal","service.degraded"]';

-- +goose Down
UPDATE notification_routes
SET kinds = '["run.failed","run.timeout","run.crashed","runner.offline","runner.token_expiring","service.fatal","service.degraded"]'
WHERE kinds = '["run.failed","run.timeout","run.crashed","run.missed","run.queue_full","runner.offline","runner.token_expiring","service.fatal","service.degraded"]';
