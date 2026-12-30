import type { RunnerDrafts } from "./runner-drafts.svelte.js";
import type { StationRunStatus } from "@runwisp/station-common";
import type { RunnerCapabilities } from "../runners/types.js";

export type TaskDistribution = "load-balanced" | "fan-out";
export type ConcurrencyBehavior = "queue" | "skip" | "terminate";
export type RestartPolicy = "never" | "always" | "on-failure";
export type LogOnFull = "drop_new" | "drop_old" | "kill";
/** Where a run's log is kept; "inherit" follows the organization setting. */
export type LogStorage = "inherit" | "archive" | "stream" | "runner";
export type CatchUpPolicy = "latest" | "all" | "skip";

/** Where a task is defined: the runner's runwisp.toml, or Station. */
type TaskSource = "toml" | "station";

/** A task is run-to-completion; a service is an always-on, daemon-supervised process. */
export type TaskKind = "task" | "service";
/** Per-instance restart backoff curve for a service. */
export type ServiceRestartBackoff = "constant" | "linear" | "exponential";

export type ServiceDesiredState = "running" | "stopped";
/** Rollup health of a service (across all its instances). */
type ServiceState = "running" | "degraded" | "stopped" | "fatal";
/** State of a single service instance. */
export type ServiceInstanceState = "running" | "restarting" | "stopped" | "fatal";
/** A control action the operator can apply to a service. */
export type ServiceControlAction = "start" | "stop" | "restart";

/** One supervised instance of a service, as reported by the daemon. */
interface ServiceInstanceStatus {
    index: number;
    state: ServiceInstanceState;
    pid?: number | null;
    startedAt?: Date | null;
    restartCount: number;
    /**
     * Failed starts in a row since the instance last ran healthy; operator
     * stops and restarts don't count. Null from daemons too old to report it.
     */
    startFails?: number | null;
    lastExitCode?: number | null;
    /** The signal that killed the latest run (SIGKILL); lastExitCode is then null. */
    lastSignal?: string;
    /** The daemon running the instance, when several daemons serve the runner. */
    daemon?: string;
    /** The instance's current or latest run. */
    runId?: string;
}

/**
 * Latest supervisor snapshot for a service, reported by the daemon and held in
 * live state only (never the durable DB). Absent when the runner is offline (the
 * snapshot expired with its connection) or the service has never reported.
 */
export interface ServiceStatus {
    taskId: string;
    state: ServiceState;
    desiredInstances: number;
    runningInstances: number;
    instances: ServiceInstanceStatus[];
    reportedAt: Date;
}

/** A task as the task list shows it (one row of GET /tasks): no script, env or settings. */
export type TaskRow = Pick<
    Task,
    | "id"
    | "name"
    | "displayName"
    | "group"
    | "description"
    | "runnerId"
    | "kind"
    | "distribution"
    | "source"
    | "enabled"
    | "manualTrigger"
    | "deletedAt"
    | "desiredState"
    | "serviceStatus"
    | "scheduleSummary"
    | "scheduleTimezone"
    | "nextRunAt"
    | "lastRunAt"
    | "lastRunId"
    | "lastRunStatus"
> & {
    /** Whether the task's runner has a live connection; undefined when unknown. */
    runnerOnline?: boolean;
    /** Declares parameters: Run now opens the task page to ask for their values. */
    hasParams?: boolean;
    /** A required parameter has no value or default: a run must pass it. */
    needsParams?: boolean;
    /**
     * The task on each of its runners, by runner, when it is on more than one
     * (a name on several runners is one task); see foldTaskRows.
     */
    copies?: TaskRow[];
};

/** One task's copy on a runner (a name on several runners is one task). */
export interface TaskCopy {
    id: string;
    runnerId: string;
    lastRunStatus?: string | null;
    /** "station" or "toml" (TaskDTO.source). */
    source?: string;
    enabled?: boolean;
    /** When its newest run started (Task.lastRunAt). */
    lastRunAt?: Date | null;
    /** Its soonest scheduled run, and that schedule's zone. */
    nextRunAt?: Date | null;
    nextRunTimezone?: string | null;
}

/**
 * The task page's runners: the ones picked are the page's scope (its runs,
 * Run now, the menu and the editors).
 */
export interface RunnerScope {
    /** Every copy the viewer may read, by runner id. */
    copies: TaskCopy[];
    /** The runners picked, the one on screen first; one at least. */
    selected: string[];
    /** Picks these runners. */
    select: (runnerIds: string[]) => void;
    /** Each runner's saved form and unsaved edits. */
    drafts: RunnerDrafts;
    /** Opens New task to put this task on another runner; omit to hide. */
    onAddRunner?: () => void;
}

/** A saved secret: its name only. toml ones come from the daemon's runwisp.toml, read-only here. */
export interface SecretRef {
    name: string;
    source: "station" | "toml";
}

/**
 * A save's changes to the secrets, by name. A name left out keeps its sealed
 * value, null removes it, value sets it, copyFrom moves another's sealed value.
 */
export type SecretPatch = Record<string, { value: string } | { copyFrom: string } | null>;

export interface Task {
    id: string;
    name: string;
    /**
     * The name to show: a compose service shows as its service ("api", not
     * "orange.api") unless that clashes on its runner. name stays the identity.
     */
    displayName: string;
    /** Optional grouping label for organising tasks in lists (mirrors the daemon's task group). */
    group?: string;
    /** Optional free-text description (mirrors the daemon's task description; arrives on sync). */
    description?: string;
    runnerId: string;
    /** Disabled: no scheduled or triggered runs. Run now still works. */
    enabled: boolean;
    /**
     * false: runwisp.toml sets manual_trigger = false, so Station can't start
     * runs of it or control the service. Absent means true.
     */
    manualTrigger?: boolean;
    /**
     * "toml": declared in the runner's runwisp.toml. It can't be deleted while
     * the TOML has it, its name and kind follow the TOML, and any other field
     * can be overridden and reset. "station": created in Station.
     */
    source: TaskSource;
    /**
     * Set when the runner's runwisp.toml stopped declaring the task: it is in
     * the trash, read-only and never run, revived if the TOML declares it
     * again, deleted for good after the trash grace.
     */
    deletedAt: Date | null;
    /** Cron of the task's soonest enabled schedule; null when it has none. */
    scheduleSummary: string | null;
    /** IANA zone scheduleSummary is evaluated in (empty = UTC). */
    scheduleTimezone?: string | null;
    nextRunAt?: Date | null;
    lastRunAt?: Date | null;
    lastRunStatus?: string | null;
    lastRunId?: string | null;
    distribution: TaskDistribution;

    // Additional fields for detail
    concurrencyLimit: number | null;
    concurrencyBehavior: ConcurrencyBehavior;
    /**
     * Cap on pending (queued) runs of this task. When the backlog is full,
     * concurrencyBehavior decides what gives (skip drops the new run, terminate
     * cancels the oldest pending, queue drops the new one). Null/≤0 = uncapped.
     */
    maxQueueSize: number | null;
    timeout: number | null;
    warnAfter: number | null;
    restartPolicy: RestartPolicy;
    maxRetries: number | null;
    retryDelay: number | null;
    retryBackoff: "linear" | "exponential" | null;
    /**
     * Per-run knobs the daemon honors on a Station-dispatched run
     * (carried through dispatch as RunPayload.taskConfig). env is overlaid
     * on the run's process env, the only way a Station shell run sets env;
     * gracefulStop is the SIGTERM→SIGKILL window in ms; logMaxSize caps per-run
     * log bytes; logOnFull is the overflow policy.
     */
    env?: Record<string, string>;
    /** The task's saved secrets, by name; Station never sends their values. */
    secrets?: SecretRef[];
    gracefulStop?: number | null;
    logMaxSize?: number | null;
    logOnFull?: LogOnFull;
    logStorage?: LogStorage;
    /**
     * `failures` classification in runwisp.toml grammar (end reasons, exit
     * codes/ranges, output:<regex>; bare replaces the default, +/- adjusts it).
     * Station-created tasks only. null = the built-in default; [] = no end
     * counts as failed.
     */
    failures?: string[] | null;
    /**
     * Missed-cron-tick policy (the Station owns scheduling, distinct from the
     * per-run offline-backoff). catchUp: latest fires one catch-up run for
     * a downtime backlog, all fires one per missed tick (capped by
     * maxCatchUpRuns, dropping the oldest), skip drops the backlog. Undefined =
     * the default (latest); maxCatchUpRuns defaults to 100 and only applies to
     * catchUp=all.
     */
    catchUp?: CatchUpPolicy;
    maxCatchUpRuns?: number | null;
    /**
     * Start jitter in milliseconds: the scheduler adds a bounded random offset in
     * [0, jitter] to each computed fire time so cron tasks sharing a fire time
     * spread out instead of stampeding. Null/0/undefined = no jitter; manual
     * "run now" is never jittered.
     */
    jitter?: number | null;
    /**
     * Always-on service fields. kind="service" makes this a daemon-supervised
     * process rather than a run-to-completion task: the Station never schedules it, it
     * declares it via service:apply and controls it via service:control.
     * instances is the desired live count; autostart brings them up the moment
     * the service is applied; restartDelay is the base backoff (ms) before each
     * instance restart; restartBackoff is the curve; backoffResetAfter is the
     * healthy-run threshold (ms) after which an instance's restart counter resets.
     */
    kind?: TaskKind;
    instances?: number | null;
    autostart?: boolean;
    restartDelay?: number | null;
    restartBackoff?: ServiceRestartBackoff | null;
    backoffResetAfter?: number | null;
    /**
     * The Station's durable desired running/stopped state for a service (read-only;
     * mutated by the start/stop/restart control actions, not by editing the
     * task). "stopped" means an operator stopped it and it must stay down across
     * a daemon restart; "running" means it should be (re)started on every
     * connecting runner. Distinct from the live state in the service-status feed.
     */
    desiredState?: ServiceDesiredState;
    /** A service's live snapshot (tasks list only); null = offline or not reported. */
    serviceStatus?: ServiceStatus | null;
    /**
     * For a runwisp.toml task: the fields set Station-side to something other
     * than the TOML value; they keep it across syncs until reset. Each shows an
     * "Overridden" mark with a reset action. Always empty for Station tasks.
     */
    overriddenFields: string[];
    /**
     * The runwisp.toml value behind each overridden field (the value a reset
     * returns to), keyed like overriddenFields. Empty for Station tasks.
     */
    tomlValues: Record<string, unknown>;
    priority: number;
    /** The execution JSON; "" while a runwisp.toml task runs its TOML's command. */
    script: string;
    /**
     * For a runwisp.toml task: the command its TOML defines, as the runner
     * resolved it (read-only). Shown while `script` is empty, and copied into
     * an editable script by "Override in Station". Undefined for Station tasks.
     */
    resolvedScript?: string;
    defaultInput: string;
    /** The parameters the task declares (`params` in runwisp.toml), keyed by name. */
    inputDefinition?: Record<string, TaskParam>;

    /** Retention age clamp in milliseconds; null = keep forever. */
    retentionInterval: number | null;
    retentionRuns: number | null;
}

/** The create form as its page submits it. */
export type NewTask = Omit<
    Task,
    "id" | "runnerId" | "enabled" | "lastRunAt" | "lastRunStatus" | "nextRunAt" | "scheduleSummary"
> & {
    /** One task is created on each. */
    runnerIds: string[];
    taskSchedules: TaskSchedule[];
    /** Duplicate: the task whose station secrets the new one copies. */
    copySecretsFrom?: string;
    /** Changes over the copied secrets (or the new task's own). */
    secretPatch: SecretPatch;
};

/** One declared task parameter; a run passes it a value or takes the default. */
export interface TaskParam {
    /** env, arg, option or flag (a flag is "true" or "false"). */
    kind?: string;
    /** "number" or "string" (the default). */
    type?: string;
    required?: boolean;
    default?: string;
    choices?: string[];
    /** Choices are suggestions; any value goes. */
    allowCustom?: boolean;
    description?: string;
    /** Declaration order; 0 sorts by name. */
    order?: number;
}

export interface TaskRunner {
    id: string;
    enabled?: boolean;
    /** The tasks on the runner; undefined = unknown. */
    taskCount?: number;
    /** When it was last connected; undefined = never. */
    lastSeenAt?: string;
    /** Daemons connected right now; undefined = unknown. */
    activeConnections?: number;
    /**
     * Whether the runner's daemon runs Station-authored tasks
     * (`RUNWISP_ALLOW=station-dispatch`). false = it only runs tasks from its
     * own runwisp.toml; null/undefined = unknown (never connected).
     */
    stationDispatch?: boolean | null;
    /** What the runner's newest connection advertised; null/undefined = unknown. */
    capabilities?: RunnerCapabilities | null;
    /** A daemon is connected right now; undefined = unknown. */
    online?: boolean;
    /** The newest live daemon's version; undefined while offline or unknown. */
    version?: string;
}

export type RunTrigger = "schedule" | "manual" | "success" | "failure" | "service";

export interface TaskRun {
    id: string;
    /** Owning task; needed by the org-wide Runs page to label and link rows. */
    taskId?: string;
    /** The owning task's name, as the run lists carry it. */
    taskName?: string;
    /** The owning task's display name (see Task.displayName), as the run lists carry it. */
    taskDisplayName?: string;
    /** Number within its task (1, 2, ...); see runNumber. */
    taskCounter?: number | null;
    runnerId: string;
    status: StationRunStatus;
    trigger: RunTrigger;
    /** A service run's 0-based instance slot. */
    instance?: number | null;
    duration: number;
    /** When it started, or when it was queued while it hasn't (see hasStarted). */
    startedAt: Date;
    /** False while startedAt is only the queue time (pending, skipped). */
    hasStarted?: boolean;
    /** When the run was queued (the row was created). Run-detail fetch only. */
    createdAt?: Date | null;
    /** When it ended. Run-detail fetch only. */
    finishedAt?: Date | null;
    /** The how-manyth retry of a failed run this is (1, 2, ...); absent when not a retry. */
    retryAttempt?: number | null;
    /** The run of the same task this one retries. */
    retryOfRunId?: string | null;
    exitCode?: number | null;
    /** Name of the signal that killed the process, e.g. "SIGKILL" (exitCode is then null). */
    signal?: string | null;
    /**
     * Daemon's terminal report; null when not reported (older runner, run
     * never spawned). isFailure decides ok or err: an ok run with a non-zero
     * exit = the task's `failures` list excluded it (older rows: err with
     * isFailure false).
     */
    isFailure?: boolean | null;
    peakMemoryBytes?: number | null;
    cpuTimeMs?: number | null;
    /** Memory times how long it was held. */
    memoryKibSeconds?: number | null;
    /**
     * Dispatch-lifecycle fields (server-derived; absent on the history-list
     * projection, present on the run-detail fetch). They drive the
     * RunStatusBanner's "what is this run waiting for" copy.
     */
    endReason?: string | null;
    /** When the pending row will next be dispatched (offline backoff). */
    nextDispatchAt?: Date | null;
    /** Backoff deferrals while pending (offline runner / full queue); drives the "attempt N" text. */
    dispatchAttempts?: number | null;
    /** Ack-timeout re-dispatches once dispatched; 0 on first dispatch. */
    ackAttempts?: number | null;
    /**
     * Pending-only: whether the runner currently has a live connection, so the
     * banner can say "runner offline" vs "waiting for a free slot".
     * null/undefined when liveness couldn't be resolved (banner falls back).
     */
    runnerOnline?: boolean | null;
    /** Terminal and its log is stored on the station (downloadable while the runner is offline). */
    hasStoredLog?: boolean;
    /** Set once the daemon acknowledged the dispatch. */
    daemonAckedAt?: Date | null;
    /** When this run was soft-deleted; set only on rows from the trash view. */
    deletedAt?: Date | null;
    /** Who ran it by hand (display name); absent for scheduled, triggered and retry runs. */
    runBy?: string | null;
    /** Who asked to stop it (display name); absent unless a user stopped it. */
    stoppedBy?: string | null;
}

/**
 * The four bulk run operations the history view can apply to a checkbox
 * selection. `rerun`/`cancel`/`delete` act on the active list; `restore` acts
 * on the trash (soft-deleted) list. Mirrors the API's bulk endpoints.
 */
export type RunBulkOp = "rerun" | "cancel" | "delete" | "restore";

/**
 * One row from the per-run lifecycle timeline
 * (GET .../runs/{runId}/events). `detail` is a compact-JSON
 * string the UI parses defensively. Rendered by RunTimeline.
 */
export interface RunEvent {
    id: string;
    ts: string | number | Date;
    kind: string;
    detail?: string | null;
}

/** startedAt sorts by creation (queue) time; the station has no other run orders. */
type RunSortKey = "startedAt" | "duration";

export interface RunQuery {
    pageSize: number;
    sortKey: RunSortKey;
    sortDirection: "asc" | "desc";
    status?: TaskRun["status"];
    trigger?: RunTrigger;
    exitCode?: number;
    dateFrom?: string;
    dateTo?: string;
    /** Org-wide Runs page only: narrow to one task / runner. */
    taskId?: string;
    runnerId?: string;
    /** true = trash view (soft-deleted only); absent/false = live runs. */
    deleted?: boolean;
}

/** The run page's views. */
export type RunView = "output" | "timeline" | "details";

export type TaskTriggerCondition = "success" | "failure" | "always";

/** Runs targetTaskId when this task finishes with condition. */
export interface TaskTrigger {
    targetTaskId: string;
    condition: TaskTriggerCondition;
    /** runner/name of the target, when known; the id stands in otherwise. */
    targetName?: string;
}

export interface TaskSchedule {
    id: string;
    cron: string;
    enabled: boolean;
    timezone: string;
    input?: string;
    nextRunAt?: number | Date | null;
}
