-- Org schema: every org's runners, tasks, executions and notifications, in
-- the shared `org` schema. Every table carries org_id and leads its primary
-- key, every index and every foreign key with it: every lookup is per org, so
-- each one seeks straight into that org's rows, and a foreign key can never
-- point at another org's row. Timestamps and durations are epoch
-- milliseconds / milliseconds (BIGINT); flags are 0/1 BIGINTs.
--
-- Column order is load-bearing for executions: the dynamic history filter
-- (org/repo/executions_filter.go) scans SELECT * positionally.
-- +goose Up
CREATE TABLE runners (
    org_id TEXT NOT NULL,
    id TEXT NOT NULL,
    enabled BIGINT NOT NULL DEFAULT 1,
    type TEXT NOT NULL DEFAULT 'host',
    concurrency_limit BIGINT,
    concurrency_behavior TEXT NOT NULL DEFAULT 'queue',
    task_names TEXT,
    updated_at BIGINT NOT NULL,
    tasks_hash TEXT,
    PRIMARY KEY (org_id, id)
);

-- created_by: the user who minted the token, so admins can find the tokens a
-- departed member set up.
CREATE TABLE runner_tokens (
    org_id TEXT NOT NULL,
    hash TEXT NOT NULL,
    runner_id TEXT NOT NULL,
    hint TEXT NOT NULL,
    created_at BIGINT NOT NULL,
    last_used_at BIGINT,
    expires_at BIGINT NOT NULL,
    created_by TEXT,
    PRIMARY KEY (org_id, hash),
    FOREIGN KEY (org_id, runner_id) REFERENCES runners(org_id, id) ON DELETE CASCADE
);

-- The runner's token list pages newest first by keyset on (created_at, hash).
CREATE INDEX idx_runner_tokens_runner_created ON runner_tokens (org_id, runner_id, created_at, hash);

-- task_group / description: the task-organisation metadata the daemon's TOML
-- carries (task_group because "group" is reserved).
-- env (JSON object of strings), graceful_stop (ms), log_max_size (bytes),
-- log_on_full (drop_new/drop_old/kill): per-run knobs carried to the daemon in
-- the dispatch taskConfig.
-- log_storage: where execution logs go (archive/stream/runner); NULL inherits
-- the org setting.
-- catch_up (latest/all/skip) / max_catch_up_runs: the missed-tick policy the
-- scheduler applies when next_run_at fell behind by more than one interval.
-- NULL = the daemon defaults ('latest', 100).
-- jitter: ms; a random offset in [0, jitter] folded into each persisted
-- next_run_at so cron tasks sharing a fire time spread out.
-- kind ('task'/NULL or 'service'), instances, autostart, restart_delay (ms),
-- restart_backoff, backoff_reset_after (ms): an always-on service the daemon
-- supervises, declared via service:apply rather than scheduled.
-- desired_state (running/stopped): the operator's wish for a service, which
-- survives daemon restarts; NULL for non-services.
-- overridden_fields: JSON array of field keys an operator edited on a
-- runner-synced task; those fields keep the station value across re-syncs.
-- failures: JSON array of runwisp.toml `failures` tokens for station-created
-- tasks; NULL = the daemon default.
-- execution_counter: the last task_counter handed out (InsertExecutionPending
-- bumps it), so each execution gets a per-task number.
-- deleted_at: a TOML task the runner's runwisp.toml no longer declares is
-- soft-deleted: hidden from the task list, revived if the TOML declares it
-- again, and purged with its runs after the trash grace, like trashed runs.
-- toml_snapshot: the task's entry from the latest sync (JSON), so an override
-- can be reset to the TOML value at once and an edit is compared against it.
-- compose_service: the compose service a runner's runwisp.toml imported the
-- task from ([compose.<alias>]), as the daemon reports it in tasks:sync. The
-- task name stays the daemon's name_format result ("orange.api" by default);
-- this is what the dashboard shows instead, see task_display_name.
CREATE TABLE tasks (
    org_id TEXT NOT NULL,
    id TEXT NOT NULL,
    runner_id TEXT NOT NULL,
    name TEXT NOT NULL,
    distribution TEXT NOT NULL DEFAULT 'load-balanced',
    concurrency_limit BIGINT,
    concurrency_behavior TEXT NOT NULL DEFAULT 'queue',
    max_queue_size BIGINT DEFAULT 1,
    restart_policy TEXT NOT NULL DEFAULT 'never',
    retry_delay BIGINT,
    retry_backoff TEXT,
    max_retries BIGINT,
    timeout BIGINT,
    priority BIGINT NOT NULL DEFAULT 0,
    script TEXT,
    sync TEXT,
    enabled BIGINT NOT NULL DEFAULT 1,
    input_definition TEXT,
    input_values TEXT,
    updated_at BIGINT NOT NULL,
    retention_runs BIGINT,
    retention_interval BIGINT,
    resolved_script TEXT,
    task_group TEXT,
    description TEXT,
    env TEXT,
    graceful_stop BIGINT,
    log_max_size BIGINT,
    log_on_full TEXT,
    catch_up TEXT,
    max_catch_up_runs BIGINT,
    kind TEXT,
    instances BIGINT,
    autostart BIGINT,
    restart_delay BIGINT,
    restart_backoff TEXT,
    backoff_reset_after BIGINT,
    jitter BIGINT,
    desired_state TEXT,
    overridden_fields TEXT,
    failures TEXT,
    log_storage TEXT,
    execution_counter BIGINT NOT NULL DEFAULT 0,
    deleted_at BIGINT,
    toml_snapshot TEXT,
    compose_service TEXT,
    PRIMARY KEY (org_id, id),
    FOREIGN KEY (org_id, runner_id) REFERENCES runners(org_id, id) ON DELETE CASCADE
);

CREATE UNIQUE INDEX uq_tasks_name_runner_id ON tasks (org_id, runner_id, name);
CREATE INDEX idx_tasks_runner_id ON tasks (org_id, runner_id);
-- The task list pages by keyset in one of two orders (repo ListTaskPage):
-- grouped tasks first by group then name, or by name. Each index matches its
-- order column for column, so a page seeks past its cursor instead of
-- sorting the org's tasks.
CREATE INDEX idx_tasks_list_group
    ON tasks (org_id, (task_group IS NULL), (COALESCE(task_group, '')), name, id);
CREATE INDEX idx_tasks_list_name ON tasks (org_id, name, id);
-- task_display_name looks up a runner's other tasks by compose service; the
-- name side of its check already has uq_tasks_name_runner_id.
CREATE INDEX idx_tasks_compose_service
    ON tasks (org_id, runner_id, compose_service) WHERE compose_service IS NOT NULL;

-- task_display_name is the name to show for a task: its compose service, or
-- its name when it has none or the service would be ambiguous on its runner
-- (another live task there has the same compose service, or is named it).
-- Then every task in the clash shows its full name. It is read-time, not
-- stored, so it holds after any create, rename, trash or restore.
-- +goose StatementBegin
CREATE FUNCTION task_display_name(p_org TEXT, p_runner TEXT, p_id TEXT, p_name TEXT, p_svc TEXT)
RETURNS TEXT LANGUAGE sql STABLE AS $$
    SELECT CASE WHEN p_svc IS NULL OR p_svc = '' OR EXISTS (
        SELECT 1 FROM tasks o
        WHERE o.org_id = p_org AND o.runner_id = p_runner AND o.id <> p_id
          AND o.deleted_at IS NULL
          AND (o.compose_service = p_svc OR o.name = p_svc)
    ) THEN p_name ELSE p_svc END
$$;
-- +goose StatementEnd

CREATE TABLE schedules (
    org_id TEXT NOT NULL,
    id TEXT NOT NULL,
    task_id TEXT NOT NULL,
    cron TEXT NOT NULL,
    timezone TEXT NOT NULL,
    enabled BIGINT NOT NULL DEFAULT 1,
    input_values TEXT,
    from_sdk BIGINT NOT NULL DEFAULT 0,
    next_run_at BIGINT,
    updated_at BIGINT NOT NULL,
    PRIMARY KEY (org_id, id),
    FOREIGN KEY (org_id, task_id) REFERENCES tasks(org_id, id) ON DELETE CASCADE
);

CREATE INDEX idx_schedules_next_run_at ON schedules (org_id, next_run_at);
CREATE INDEX idx_schedules_task_id ON schedules (org_id, task_id);

CREATE TABLE task_triggers (
    org_id TEXT NOT NULL,
    source_task_id TEXT NOT NULL,
    target_task_id TEXT NOT NULL,
    condition TEXT NOT NULL DEFAULT 'success',
    PRIMARY KEY (org_id, source_task_id, target_task_id, condition),
    FOREIGN KEY (org_id, source_task_id) REFERENCES tasks(org_id, id) ON DELETE CASCADE,
    FOREIGN KEY (org_id, target_task_id) REFERENCES tasks(org_id, id) ON DELETE CASCADE
);

