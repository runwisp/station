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

-- Dispatch lifecycle: `dispatched` sits between `pending` and `running`. The
-- daemon confirms receipt with execution:ack (daemon_acked_at); until then
-- the scheduler enforces ack_deadline and re-publishes a bounded number of
-- times (ack_attempts). ack_deadline doubles as the stop deadline while
-- status = 'stopping'.
-- created_at: the queuedAt anchor for the dashboard.
-- deleted_at: soft delete. Hides a terminal row from the history lists for an
-- undo window; the hard-delete sweep removes it later.
-- is_failure (0/1, the task's `failures` verdict), peak_memory_bytes,
-- cpu_time_ms: what the daemon reports about a finished run; NULL when
-- unknown.
-- queued_at: when a pending execution was first deferred for want of a
-- concurrency slot. Marks the rows a freed slot rewinds
-- (RewindQueuedByRunner); NULL = never queued.
-- triggered_by_user_id / stopped_by_user_id: who ran or stopped the execution
-- by hand. NULL for runs the scheduler started (cron, trigger chain, retry)
-- and for stops it decided.
-- service_instance: the instance slot of a service run (0-based), which its
-- daemon started on its own; NULL for every other run.
CREATE TABLE executions (
    org_id TEXT NOT NULL,
    id TEXT NOT NULL,
    task_id TEXT NOT NULL,
    schedule_id TEXT,
    runner_id TEXT NOT NULL,
    runner_connection_id TEXT,
    runner_connection_fingerprint TEXT,
    status TEXT NOT NULL DEFAULT 'pending',
    started_at BIGINT,
    finished_at BIGINT,
    exit_code BIGINT,
    end_reason TEXT,
    log_path TEXT,
    log_size BIGINT,
    script TEXT,
    input_values TEXT,
    retry_of_execution_id TEXT,
    retry_attempt BIGINT NOT NULL DEFAULT 0,
    dispatch_after BIGINT,
    priority BIGINT NOT NULL DEFAULT 0,
    triggered_by TEXT NOT NULL,
    triggered_by_execution_id TEXT,
    idempotency_key TEXT,
    updated_at BIGINT NOT NULL,
    dispatch_attempts BIGINT NOT NULL DEFAULT 0,
    expected_terminal_by BIGINT,
    task_counter BIGINT NOT NULL DEFAULT 0,
    daemon_acked_at BIGINT,
    ack_deadline BIGINT,
    ack_attempts BIGINT NOT NULL DEFAULT 0,
    created_at BIGINT NOT NULL DEFAULT 0,
    deleted_at BIGINT,
    is_failure BIGINT,
    peak_memory_bytes BIGINT,
    cpu_time_ms BIGINT,
    queued_at BIGINT,
    triggered_by_user_id TEXT,
    stopped_by_user_id TEXT,
    service_instance BIGINT,
    PRIMARY KEY (org_id, id),
    FOREIGN KEY (org_id, task_id) REFERENCES tasks(org_id, id) ON DELETE CASCADE,
    FOREIGN KEY (org_id, schedule_id) REFERENCES schedules(org_id, id) ON DELETE CASCADE,
    FOREIGN KEY (org_id, runner_id) REFERENCES runners(org_id, id) ON DELETE CASCADE,
    -- A retry or trigger child outlives its parent and only loses the link.
    -- SET NULL names its column: nulling org_id too would break NOT NULL.
    FOREIGN KEY (org_id, retry_of_execution_id) REFERENCES executions(org_id, id)
        ON DELETE SET NULL (retry_of_execution_id),
    FOREIGN KEY (org_id, triggered_by_execution_id) REFERENCES executions(org_id, id)
        ON DELETE SET NULL (triggered_by_execution_id)
);

-- Execution indexes are sized for history that is kept forever: every hot
-- lookup seeks, and no index is paid for on writes without a reader.
CREATE INDEX idx_executions_task ON executions (org_id, task_id, id);
CREATE INDEX idx_executions_runner ON executions (org_id, runner_id, id);
CREATE INDEX idx_executions_runner_pending ON executions (org_id, runner_id, status, runner_connection_id, id);

CREATE INDEX idx_executions_timeout_recon
    ON executions (org_id, status, expected_terminal_by)
    WHERE expected_terminal_by IS NOT NULL;

CREATE INDEX idx_executions_ack_deadline
    ON executions (org_id, status, ack_deadline)
    WHERE ack_deadline IS NOT NULL;

-- The hot dispatch query (ListPendingDue), every scheduler cycle. Partial, so
-- it holds only the live pending rows, in the query's ORDER BY: dispatch cost
-- is O(pending), not O(history).
CREATE INDEX idx_executions_pending_due
    ON executions (org_id, priority DESC, dispatch_after NULLS FIRST, id)
    WHERE status = 'pending';

-- The trash views filter on deleted_at IS NOT NULL, a small minority.
CREATE INDEX idx_executions_deleted ON executions (org_id, deleted_at) WHERE deleted_at IS NOT NULL;

-- Serves the retention keep-N cutoff (MAX(task_counter) per task) and keeps
-- the per-task numbers unique. Raw inserts that leave task_counter at 0 (test
-- fixtures) must set distinct values themselves.
CREATE UNIQUE INDEX idx_executions_task_counter ON executions (org_id, task_id, task_counter);

-- Retention evicts a task's oldest live executions on every insert; without
-- this its scan would also walk every soft-deleted row.
CREATE INDEX idx_executions_task_live
    ON executions (org_id, task_id, task_counter) WHERE deleted_at IS NULL;

-- The run lists page by keyset in creation order (the primary key,
-- idx_executions_task, idx_executions_runner) or by duration. These serve the
-- duration order for the org-wide, task and runner lists; the expression must
-- match repo runDurationKey, or the planner sorts instead of seeking.
CREATE INDEX idx_executions_org_duration
    ON executions (org_id, (COALESCE(finished_at - started_at, -1)), id);
CREATE INDEX idx_executions_task_duration
    ON executions (org_id, task_id, (COALESCE(finished_at - started_at, -1)), id);
CREATE INDEX idx_executions_runner_duration
    ON executions (org_id, runner_id, (COALESCE(finished_at - started_at, -1)), id);

-- Child lookups of the two self-referencing foreign keys: deleting an
-- execution finds its retry children (CASCADE) and trigger children (SET
-- NULL) through these. Partial: most rows are neither.
CREATE INDEX idx_executions_retry_of ON executions (org_id, retry_of_execution_id)
    WHERE retry_of_execution_id IS NOT NULL;

CREATE INDEX idx_executions_triggered_by ON executions (org_id, triggered_by_execution_id)
    WHERE triggered_by_execution_id IS NOT NULL;

-- Only schedule fires carry an idempotency key; NULL keys never conflict.
CREATE UNIQUE INDEX uq_executions_idempotency ON executions (org_id, task_id, idempotency_key)
    WHERE idempotency_key IS NOT NULL;

CREATE TABLE runner_connections (
    org_id TEXT NOT NULL,
    id TEXT NOT NULL,
    runner_id TEXT NOT NULL,
    fingerprint TEXT,
    agent_version TEXT,
    ip TEXT,
    capabilities TEXT,
    concurrency_limit BIGINT,
    connected_at BIGINT NOT NULL,
    disconnected_at BIGINT,
    last_heartbeat BIGINT NOT NULL,
    PRIMARY KEY (org_id, id),
    FOREIGN KEY (org_id, runner_id) REFERENCES runners(org_id, id) ON DELETE CASCADE
);

-- The runner's connection list pages newest first by keyset on
-- (connected_at, id); the partial index serves the open connections alone.
CREATE INDEX idx_runner_connections_runner_at
    ON runner_connections (org_id, runner_id, connected_at, id);
CREATE INDEX idx_runner_connections_open
    ON runner_connections (org_id, runner_id, connected_at, id)
    WHERE disconnected_at IS NULL;

-- Per-execution timeline: one row per lifecycle transition or diagnostic, so
-- a stuck execution can always explain what it is waiting for.
CREATE TABLE execution_events (
    org_id TEXT NOT NULL,
    id TEXT NOT NULL,
    execution_id TEXT NOT NULL,
    ts BIGINT NOT NULL,
    kind TEXT NOT NULL,
    detail TEXT,
    PRIMARY KEY (org_id, id),
    FOREIGN KEY (org_id, execution_id) REFERENCES executions(org_id, id) ON DELETE CASCADE
);

CREATE INDEX idx_execution_events_execution ON execution_events (org_id, execution_id, ts, id);

-- Notification channels. config is a JSON object of non-secret fields
-- (returned by the API); secret_enc is the secretbox-sealed JSON of the secret
-- ones (webhook URLs, tokens, passwords), never returned.
-- last_ok_at / last_error_at / last_error: the outcome of the channel's
-- latest delivery, so the dashboard can show a channel that keeps failing.
CREATE TABLE notifiers (
    org_id       TEXT NOT NULL,
    id           TEXT NOT NULL,
    type         TEXT NOT NULL,
    enabled      BIGINT NOT NULL DEFAULT 1,
    display_name TEXT NOT NULL DEFAULT '',
    config       TEXT NOT NULL DEFAULT '{}',
    secret_enc   TEXT NOT NULL DEFAULT '',
    created_at   BIGINT NOT NULL,
    updated_at   BIGINT NOT NULL,
    last_ok_at   BIGINT,
    last_error_at BIGINT,
    last_error   TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (org_id, id)
);

-- Routing rules: a predicate (kinds / min severity / task glob) -> notifier
-- IDs. Empty kinds, min_severity or task_glob match everything.
CREATE TABLE notification_routes (
    org_id       TEXT NOT NULL,
    id           TEXT NOT NULL,
    enabled      BIGINT NOT NULL DEFAULT 1,
    kinds        TEXT NOT NULL DEFAULT '[]',
    min_severity TEXT NOT NULL DEFAULT '',
    task_glob    TEXT NOT NULL DEFAULT '',
    notifier_ids TEXT NOT NULL DEFAULT '[]',
    created_at   BIGINT NOT NULL,
    updated_at   BIGINT NOT NULL,
    PRIMARY KEY (org_id, id)
);

-- In-app inbox. Repeats of one fingerprint within a window fold into one row
-- (count++, occurrences ring). Read state is per user (notification_reads).
-- runner_id: the runner a notification is about, so the inbox can link to it;
-- '' when there is none.
CREATE TABLE notifications (
    org_id           TEXT NOT NULL,
    id               TEXT NOT NULL,
    fingerprint      TEXT NOT NULL,
    kind             TEXT NOT NULL,
    severity         TEXT NOT NULL,
    task_name        TEXT NOT NULL DEFAULT '',
    task_id          TEXT NOT NULL DEFAULT '',
    execution_id     TEXT NOT NULL DEFAULT '',
    title            TEXT NOT NULL,
    body             TEXT NOT NULL DEFAULT '',
    count            BIGINT NOT NULL DEFAULT 1,
    occurrences      TEXT NOT NULL DEFAULT '[]',
    created_at       BIGINT NOT NULL,
    last_occurred_at BIGINT NOT NULL,
    runner_id        TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (org_id, id)
);

CREATE INDEX idx_notifications_fingerprint ON notifications (org_id, fingerprint, last_occurred_at DESC);
-- The inbox pages newest first by keyset on (last_occurred_at, id).
CREATE INDEX idx_notifications_inbox ON notifications (org_id, last_occurred_at DESC, id DESC);

-- Inbox read state per user: a notification is read for a user once they read
-- it at or after its last occurrence, so a coalesced repeat re-surfaces it for
-- everyone without touching these rows.
CREATE TABLE notification_reads (
    org_id          TEXT NOT NULL,
    user_id         TEXT NOT NULL,
    notification_id TEXT NOT NULL,
    read_at         BIGINT NOT NULL,
    PRIMARY KEY (org_id, user_id, notification_id),
    FOREIGN KEY (org_id, notification_id) REFERENCES notifications (org_id, id) ON DELETE CASCADE
);

CREATE INDEX idx_notification_reads_notification ON notification_reads (org_id, notification_id);

-- Org-wide preferences, one row per org created on first write. log_storage
-- NULL (or no row) = the deployment default. retention_runs /
-- audit_retention_days: NULL inherits the station default
-- (RUNWISP_RETENTION_RUNS, RUNWISP_AUDIT_RETENTION); 0 keeps everything.
CREATE TABLE org_settings (
    org_id      TEXT NOT NULL PRIMARY KEY,
    log_storage TEXT,
    retention_runs BIGINT,
    audit_retention_days BIGINT
);

-- Management actions per org, written after each change commits. actor_kind
-- is user, api_token or system; actor_user_id is the user behind a session or
-- an API token; actor_ip the client IP of the request (trusted-proxy aware),
-- NULL for system events. Rows older than the configured retention are
-- deleted as new ones are written.
CREATE TABLE audit_events (
    org_id        TEXT NOT NULL,
    id            TEXT NOT NULL,
    at            BIGINT NOT NULL,
    actor_user_id TEXT,
    actor_kind    TEXT NOT NULL,
    action        TEXT NOT NULL,
    target_kind   TEXT NOT NULL DEFAULT '',
    target_id     TEXT NOT NULL DEFAULT '',
    target_name   TEXT NOT NULL DEFAULT '',
    details       JSONB NOT NULL DEFAULT '{}',
    actor_ip      TEXT,
    PRIMARY KEY (org_id, id)
);

CREATE INDEX idx_audit_events_at ON audit_events (org_id, at);

-- The index over the log archives stored on the station (internal/logindex).
--
-- log_index_entries has one row per archived run. AttachExecutionLogArchive
-- inserts it with the archive, as the indexer's durable work marker:
--   pending  staged and shard_id NULL: the sketch is still to be built;
--   staged   staged holds the run's entry packed as a one-entry shard, until
--            the org's staged entries are packed into a shard blob;
--   packed   shard_id names the log_index_shards row whose blob holds it.
-- bucket_day is the UTC day the run ended, set once the sketch is built.
--
-- log_index_shards has one row per shard blob ({org}/index/{day}/{id}.lx).
-- entries is how many runs the blob holds. A packed entry's row outlives the
-- packing and cascades with its run on every delete path, so the rows still
-- naming a shard are its live entries; a shard down to three quarters live
-- is rewritten without the rest.
CREATE TABLE log_index_entries (
    org_id       TEXT NOT NULL,
    execution_id TEXT NOT NULL,
    bucket_day   DATE,
    shard_id     TEXT,
    staged       BYTEA,
    PRIMARY KEY (org_id, execution_id),
    FOREIGN KEY (org_id, execution_id) REFERENCES executions (org_id, id) ON DELETE CASCADE
);

CREATE INDEX idx_log_index_entries_unpacked ON log_index_entries (org_id, bucket_day) WHERE shard_id IS NULL;
CREATE INDEX idx_log_index_entries_shard ON log_index_entries (org_id, shard_id) WHERE shard_id IS NOT NULL;

CREATE TABLE log_index_shards (
    org_id     TEXT NOT NULL,
    id         TEXT NOT NULL,
    bucket_day DATE NOT NULL,
    key        TEXT NOT NULL,
    entries    INTEGER NOT NULL,
    bytes      BIGINT NOT NULL,
    PRIMARY KEY (org_id, id)
);

CREATE INDEX idx_log_index_shards_day ON log_index_shards (org_id, bucket_day);
