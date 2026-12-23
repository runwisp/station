-- Alerts for runs that take too long or start late.
--
-- tasks.warn_after: ms a run may go on before one run.long_running alert,
-- NULL or 0 = none.
--
-- executions.alert_at: when the active run is next worth an alert. Until it
-- runs that is run.late, once it runs run.long_running (see
-- MarkExecutionRunning). NULL = nothing to alert about, or already alerted, so
-- the runs waiting during the upgrade stay quiet.
--
-- A notification rule still about exactly the Failures gains both kinds.
-- +goose Up
ALTER TABLE tasks ADD COLUMN warn_after BIGINT;
ALTER TABLE executions ADD COLUMN alert_at BIGINT;

UPDATE notification_routes SET kinds = '["run.failed","run.timeout","run.crashed","run.missed","run.queue_full","run.late","run.long_running","run.recovered","runner.offline","runner.online","runner.token_expiring","service.fatal","service.degraded","service.recovered","checkin.failed","checkin.missed","checkin.recovered","checkin.machine_missed","checkin.machine_recovered"]'
WHERE kinds = '["run.failed","run.timeout","run.crashed","run.missed","run.queue_full","run.recovered","runner.offline","runner.online","runner.token_expiring","service.fatal","service.degraded","service.recovered","checkin.failed","checkin.missed","checkin.recovered","checkin.machine_missed","checkin.machine_recovered"]';

-- +goose Down
UPDATE notification_routes SET kinds = '["run.failed","run.timeout","run.crashed","run.missed","run.queue_full","run.recovered","runner.offline","runner.online","runner.token_expiring","service.fatal","service.degraded","service.recovered","checkin.failed","checkin.missed","checkin.recovered","checkin.machine_missed","checkin.machine_recovered"]'
WHERE kinds = '["run.failed","run.timeout","run.crashed","run.missed","run.queue_full","run.late","run.long_running","run.recovered","runner.offline","runner.online","runner.token_expiring","service.fatal","service.degraded","service.recovered","checkin.failed","checkin.missed","checkin.recovered","checkin.machine_missed","checkin.machine_recovered"]';
ALTER TABLE executions DROP COLUMN alert_at;
ALTER TABLE tasks DROP COLUMN warn_after;
