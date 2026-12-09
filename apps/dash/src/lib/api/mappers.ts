import type {
    Runner,
    RunnerConnection,
    RunnerLiveConnection,
    RunnerSystemStats,
    RunnerTask,
    RunnerToken,
    Task,
    TaskRow,
    TaskRun,
    TaskRunner,
    MemberRole,
    Role,
    ServiceStatus,
} from "@runwisp/station-ui";
import type { components } from "./schema";
import { parseJsonStringRecord } from "../utils";

type RunDTO = components["schemas"]["RunDTO"];
type RunnerDTO = components["schemas"]["RunnerDTO"];
type RunnerListItemDTO = components["schemas"]["RunnerListItemDTO"];
type RunnerConnectionDTO = components["schemas"]["RunnerConnectionDTO"];
type LiveConnectionDTO = components["schemas"]["LiveConnectionDTO"];
type RunnerTokenDTO = components["schemas"]["RunnerTokenDTO"];
type TaskDTO = components["schemas"]["TaskDTO"];
type TaskListItemDTO = components["schemas"]["TaskListItemDTO"];
type RoleDTO = components["schemas"]["RoleDTO"];
type ServiceStatusDTO = components["schemas"]["ServiceStatusDTO"];

export function deriveRunnerStatus(
    enabled: boolean,
    activeConnections: number,
): "active" | "offline" | "disabled" {
    if (!enabled) return "disabled";
    return activeConnections > 0 ? "active" : "offline";
}

export function toRunner(r: RunnerDTO, activeConnections: number): Runner {
    return {
        stationDispatch: r.stationDispatch ?? null,
        id: r.id,
        enabled: r.enabled,
        concurrencyLimit: r.concurrencyLimit ?? null,
        updatedAt: r.updatedAt,
        lastSeenAt: r.lastSeenAt,
        tokenExpiresAt: r.tokenExpiresAt,
        closeReason: r.closeReason,
        expiredTokenAt: r.expiredTokenAt,
        status: deriveRunnerStatus(r.enabled, activeConnections),
        activeConnections,
        env: r.env ?? null,
    };
}

/** A runners-list row: the runner plus its live state and task count. */
export function toRunnerListItem(r: RunnerListItemDTO): Runner {
    return {
        ...toRunner(r, r.activeConnections),
        version: r.version,
        lastHeartbeat: r.lastHeartbeat,
        taskCount: r.taskCount,
        system: (r.system as RunnerSystemStats | undefined) ?? null,
    };
}

export function toTaskRunner(r: RunnerDTO): TaskRunner {
    return {
        id: r.id,
        taskNames: r.taskNames ?? [],
        stationDispatch: r.stationDispatch ?? null,
        capabilities: r.capabilities ?? null,
    };
}

export function toRunnerConnection(c: RunnerConnectionDTO): RunnerConnection {
    return {
        id: c.id,
        runnerId: c.runnerId,
        fingerprint: c.fingerprint ?? null,
        agentVersion: c.agentVersion ?? null,
        ip: c.ip,
        concurrencyLimit: c.concurrencyLimit ?? null,
        connectedAt: c.connectedAt,
        lastHeartbeat: c.lastHeartbeat,
        activeRuns: c.activeRuns ?? 0,
        capabilities: c.capabilities ?? null,
    };
}

// activeRunnerConnections drops disconnected rows and projects to the UI shape.
export function activeRunnerConnections(list: RunnerConnectionDTO[]): RunnerConnection[] {
    return list.filter((c) => !c.disconnectedAt).map(toRunnerConnection);
}

// toLiveConnection projects the live registry row to the UI shape.
export function toLiveConnection(c: LiveConnectionDTO): RunnerLiveConnection {
    return {
        connectionId: c.connectionId,
        agentVersion: c.agentVersion ?? undefined,
        connectedAt: c.connectedAt,
        lastHeartbeat: c.lastHeartbeat,
        restart: { available: c.restart.available, reason: c.restart.reason ?? undefined },
    };
}

export function toRunnerToken(t: RunnerTokenDTO): RunnerToken {
    return {
        hash: t.hash,
        hint: t.hint,
        createdAt: t.createdAt,
        expiresAt: t.expiresAt,
        lastUsedAt: t.lastUsedAt ?? null,
        createdByName: t.createdByName,
    };
}

export function toRunnerTask(t: TaskListItemDTO): RunnerTask {
    return {
        id: t.id,
        name: t.name,
        displayName: t.displayName,
        distribution: t.distribution as RunnerTask["distribution"],
        enabled: t.enabled,
        lastRunStatus: t.lastRunStatus ?? undefined,
        lastRunAt: t.lastRunAt ?? undefined,
        lastRunDurationMs: t.lastRunDurationMs ?? undefined,
        lastRunId: t.lastRunId ?? undefined,
        hasParams: t.hasParams,
        kind: t.kind === "service" ? "service" : "task",
        serviceStatus: t.serviceStatus ? toServiceStatus(t.serviceStatus) : null,
    };
}

export function toTaskRun(e: RunDTO): TaskRun {
    return {
        id: e.id,
        taskId: e.taskId,
        taskName: e.taskName,
        taskDisplayName: e.taskDisplayName,
        taskCounter: e.taskCounter,
        runnerId: e.runnerId,
        status: e.status as TaskRun["status"],
        trigger: e.trigger as TaskRun["trigger"],
        instance: e.instance ?? null,
        // A running row has no durationMs yet: show the time elapsed so far.
        duration:
            e.durationMs ?? (e.startedAt ? Math.max(0, Date.now() - Date.parse(e.startedAt)) : 0),
        // A pending row hasn't started: show when it was queued (the id, and so
        // the list's sort order, follows creation), not its last backoff bump.
        startedAt: new Date(e.startedAt ?? e.createdAt),
        hasStarted: e.startedAt != null,
        createdAt: new Date(e.createdAt),
        finishedAt: e.finishedAt ? new Date(e.finishedAt) : null,
        retryAttempt: e.retryAttempt ?? null,
        retryOfRunId: e.retryOfRunId ?? null,
        exitCode: e.exitCode ?? null,
        signal: e.signal ?? null,
        isFailure: e.isFailure ?? null,
        peakMemoryBytes: e.peakMemoryBytes ?? null,
        cpuTimeMs: e.cpuTimeMs ?? null,
        endReason: e.endReason ?? null,
        nextDispatchAt: e.nextDispatchAt ? new Date(e.nextDispatchAt) : null,
        dispatchAttempts: e.dispatchAttempts ?? null,
        ackAttempts: e.ackAttempts ?? null,
        runnerOnline: e.runnerOnline ?? null,
        hasStoredLog: e.hasStoredLog,
        daemonAckedAt: e.daemonAckedAt ? new Date(e.daemonAckedAt) : null,
        deletedAt: e.deletedAt ? new Date(e.deletedAt) : null,
    };
}

// toTaskRow maps one row of the task list (GET /tasks), which leaves the
// script, env and settings out.
export function toTaskRow(t: TaskListItemDTO): TaskRow {
    return {
        id: t.id,
        name: t.name,
        displayName: t.displayName,
        group: t.group ?? "",
        description: t.description ?? "",
        runnerId: t.runnerId,
        kind: t.kind,
        distribution: t.distribution as TaskRow["distribution"],
        source: t.source,
        enabled: t.enabled,
        manualTrigger: t.manualTrigger,
        deletedAt: t.deletedAt ? new Date(t.deletedAt) : null,
        desiredState: (t.desiredState ?? undefined) as TaskRow["desiredState"],
        serviceStatus: t.serviceStatus ? toServiceStatus(t.serviceStatus) : null,
        scheduleSummary: t.nextRunCron ?? null,
        scheduleTimezone: t.nextRunTimezone ?? null,
        nextRunAt: t.nextRunAt ? new Date(t.nextRunAt) : null,
        lastRunAt: t.lastRunAt ? new Date(t.lastRunAt) : null,
        lastRunId: t.lastRunId ?? null,
        lastRunStatus: t.lastRunStatus ?? null,
        runnerOnline: t.runnerOnline,
        hasParams: t.hasParams,
        needsParams: t.needsParams,
    };
}

export function toTask(t: TaskDTO, pretty = false): Task {
    const stringify = (v: unknown) =>
        pretty ? JSON.stringify(v ?? {}, null, 2) : JSON.stringify(v ?? {});
    return {
        id: t.id,
        name: t.name,
        displayName: t.displayName,
        // Empty string, not undefined: these feed text Inputs in the editor via
        // bind:value, and binding undefined to an Input with a "" fallback throws
        // Svelte's props_invalid_value. "" round-trips as a cleared field; the
        // create form initialises the same way.
        group: t.group ?? "",
        description: t.description ?? "",
        runnerId: t.runnerId,
        enabled: t.enabled,
        manualTrigger: t.manualTrigger,
        source: t.source,
        deletedAt: t.deletedAt ? new Date(t.deletedAt) : null,
        distribution: t.distribution as Task["distribution"],
        concurrencyLimit: t.concurrencyLimit ?? null,
        concurrencyBehavior: t.concurrencyBehavior as Task["concurrencyBehavior"],
        maxQueueSize: t.maxQueueSize ?? null,
        restartPolicy: t.restartPolicy as Task["restartPolicy"],
        retryDelay: t.retryDelay ?? null,
        retryBackoff: (t.retryBackoff ?? null) as Task["retryBackoff"],
        maxRetries: t.maxRetries ?? null,
        timeout: t.timeout ?? null,
        env: t.env ?? undefined,
        gracefulStop: t.gracefulStop ?? null,
        logMaxSize: t.logMaxSize ?? null,
        logOnFull: (t.logOnFull ?? undefined) as Task["logOnFull"],
        logStorage: t.logStorage as Task["logStorage"],
        failures: t.failures ?? null,
        catchUp: (t.catchUp ?? undefined) as Task["catchUp"],
        maxCatchUpRuns: t.maxCatchUpRuns ?? null,
        jitter: t.jitter ?? null,
        kind: (t.kind ?? undefined) as Task["kind"],
        instances: t.instances ?? null,
        autostart: t.autostart ?? false,
        restartDelay: t.restartDelay ?? null,
        restartBackoff: (t.restartBackoff ?? null) as Task["restartBackoff"],
        backoffResetAfter: t.backoffResetAfter ?? null,
        desiredState: (t.desiredState ?? undefined) as Task["desiredState"],
        serviceStatus: t.serviceStatus ? toServiceStatus(t.serviceStatus) : null,
        overriddenFields: t.overriddenFields ?? [],
        tomlValues: t.tomlValues ?? {},
        priority: t.priority,
        // Empty while a runwisp.toml task runs its TOML's command.
        script: t.script ? stringify(t.script) : "",
        resolvedScript: t.resolvedScript ? stringify(t.resolvedScript) : undefined,
        defaultInput: stringify(t.inputValues),
        inputDefinition: t.inputDefinition ?? {},
        // Getting one task carries its next and last run; a create or update
        // answer omits them, which maps to null.
        scheduleSummary: t.nextRunCron ?? null,
        scheduleTimezone: t.nextRunTimezone ?? null,
        nextRunAt: t.nextRunAt ? new Date(t.nextRunAt) : null,
        lastRunAt: t.lastRunAt ? new Date(t.lastRunAt) : null,
        lastRunId: t.lastRunId ?? null,
        lastRunStatus: t.lastRunStatus ?? null,
        retentionInterval: t.retentionInterval ?? null,
        retentionRuns: t.retentionRuns ?? null,
    };
}

// toRole projects a role DTO to the org-scoped Role view used by the roles
// pages. orgId is threaded in by the caller (it owns the active-org context).
export function toRole(r: RoleDTO, orgId: string): Role {
    return {
        id: r.id,
        orgId,
        name: r.name,
        description: r.description,
        permissions: r.permissions ?? [],
        memberCount: r.memberCount,
        invitedCount: r.invitedCount,
    };
}

export function toMemberRole(r: RoleDTO): MemberRole {
    return {
        id: r.id,
        name: r.name,
        description: r.description ?? "",
        permissions: r.permissions ?? [],
    };
}

// serializeSchedules maps the editor's schedule rows onto the API's nested
// schedule-input shape. Each schedule round-trips its own input (parsed from
// the editor's JSON string): a runner-synced schedule keeps its SDK default,
// and nothing clobbers a schedule's input with a task-level value.
export function serializeSchedules(
    schedules: { cron: string; timezone: string; enabled: boolean; input?: string }[],
) {
    return schedules.map((s) => ({
        cron: s.cron,
        timezone: s.timezone,
        enabled: s.enabled,
        inputValues: parseJsonStringRecord(s.input ?? "{}"),
    }));
}

// CLEARABLE are the optional task fields a PATCH resets through `clear`:
// serializeTaskPayload omits a null one, which the backend reads as unchanged.
export const CLEARABLE = [
    "concurrencyLimit",
    "maxQueueSize",
    "retryDelay",
    "retryBackoff",
    "maxRetries",
    "timeout",
    "gracefulStop",
    "logMaxSize",
    "maxCatchUpRuns",
    "jitter",
    "instances",
    "restartDelay",
    "restartBackoff",
    "backoffResetAfter",
    "retentionRuns",
    "retentionInterval",
    "failures",
] as const satisfies readonly (keyof Task)[];

// serializeTaskPayload builds the task body fields shared by create (POST) and
// edit (PATCH). Callers add the request-specific fields on top: runnerId +
// enabled on create, enabled on edit.
export function serializeTaskPayload(
    task: Pick<
        Task,
        | "name"
        | "group"
        | "description"
        | "distribution"
        | "concurrencyLimit"
        | "concurrencyBehavior"
        | "maxQueueSize"
        | "restartPolicy"
        | "retryDelay"
        | "retryBackoff"
        | "maxRetries"
        | "timeout"
        | "env"
        | "gracefulStop"
        | "logMaxSize"
        | "logOnFull"
        | "logStorage"
        | "failures"
        | "catchUp"
        | "maxCatchUpRuns"
        | "jitter"
        | "kind"
        | "instances"
        | "autostart"
        | "restartDelay"
        | "restartBackoff"
        | "backoffResetAfter"
        | "retentionInterval"
        | "retentionRuns"
        | "priority"
    >,
    /** undefined leaves the script as it is (a runwisp.toml task's command). */
    script: Record<string, unknown> | undefined,
    inputValues: Record<string, string>,
    schedules: ReturnType<typeof serializeSchedules>,
) {
    return {
        name: task.name,
        group: task.group ?? undefined,
        description: task.description ?? undefined,
        distribution: task.distribution,
        concurrencyLimit: task.concurrencyLimit ?? undefined,
        concurrencyBehavior: task.concurrencyBehavior,
        maxQueueSize: task.maxQueueSize ?? undefined,
        restartPolicy: task.restartPolicy,
        retryDelay: task.retryDelay ?? undefined,
        retryBackoff: task.retryBackoff ?? undefined,
        maxRetries: task.maxRetries ?? undefined,
        timeout: task.timeout ?? undefined,
        // Sent even when empty: an omitted env is left unchanged, so removing
        // the last variable has to go out as {} (the backend reads {} as none).
        env: task.env ?? {},
        gracefulStop: task.gracefulStop ?? undefined,
        logMaxSize: task.logMaxSize ?? undefined,
        logOnFull: task.logOnFull ?? undefined,
        logStorage: task.logStorage ?? undefined,
        // null (default) is omitted here, and an edit resets it through CLEARABLE.
        failures: task.failures ?? undefined,
        catchUp: task.catchUp ?? undefined,
        maxCatchUpRuns: task.maxCatchUpRuns ?? undefined,
        jitter: task.jitter ?? undefined,
        kind: task.kind ?? "task",
        instances: task.instances ?? undefined,
        autostart: task.autostart ?? undefined,
        restartDelay: task.restartDelay ?? undefined,
        restartBackoff: task.restartBackoff ?? undefined,
        backoffResetAfter: task.backoffResetAfter ?? undefined,
        retentionInterval: task.retentionInterval ?? undefined,
        retentionRuns: task.retentionRuns ?? undefined,
        priority: task.priority,
        // The editor keeps blank lines at the end while typing; they go on save.
        script:
            typeof script?.script === "string"
                ? { ...script, script: script.script.trimEnd() }
                : script,
        inputValues,
        schedules,
    };
}

// toServiceStatus projects the service-status DTO onto the station-ui ServiceStatus
// view (dates parsed, nulls normalised to []). available=false on the wire is
// represented by the caller passing null rather than calling this.
export function toServiceStatus(s: ServiceStatusDTO): ServiceStatus {
    return {
        taskId: s.taskId,
        state: s.state,
        desiredInstances: s.desiredInstances,
        runningInstances: s.runningInstances,
        reportedAt: new Date(s.reportedAt),
        instances: (s.instances ?? []).map((i) => ({
            index: i.index,
            state: i.state,
            pid: i.pid ?? null,
            startedAt: i.startedAt ? new Date(i.startedAt) : null,
            restartCount: i.restartCount,
            startFails: i.startFails ?? null,
            lastExitCode: i.lastExitCode ?? null,
            lastSignal: i.lastSignal || undefined,
            daemon: i.daemon || undefined,
            runId: i.runId || undefined,
        })),
    };
}

/**
 * ServiceStatusFrame is the live SSE payload Hub publishes on each supervisor
 * change (msg.ServiceStatusEvent). It mirrors ServiceStatusDTO field-for-field
 * except timestamps arrive as unix-ms numbers rather than ISO strings (and it
 * carries orgId/runnerId the view ignores). SSE endpoints aren't modelled in
 * the OpenAPI doc, so the shape is declared here.
 */
export interface ServiceStatusFrame {
    taskId: string;
    /** removed: no daemon has the service any more. */
    state: ServiceStatus["state"] | "removed";
    desiredInstances: number;
    runningInstances: number;
    reportedAt: number;
    instances: {
        index: number;
        state: ServiceStatus["instances"][number]["state"];
        pid?: number;
        startedAt?: number;
        restartCount: number;
        startFails?: number;
        lastExitCode?: number | null;
        lastSignal?: string;
        daemon?: string;
        runId?: string;
    }[];
}

// serviceStatusFrameToStatus projects a live SSE frame onto the same station-ui
// ServiceStatus view as toServiceStatus, parsing the unix-ms timestamps. A
// startedAt of 0 (instance never started) normalises to null.
export function serviceStatusFrameToStatus(
    f: ServiceStatusFrame & { state: ServiceStatus["state"] },
): ServiceStatus {
    return {
        taskId: f.taskId,
        state: f.state,
        desiredInstances: f.desiredInstances,
        runningInstances: f.runningInstances,
        reportedAt: new Date(f.reportedAt),
        instances: (f.instances ?? []).map((i) => ({
            index: i.index,
            state: i.state,
            pid: i.pid ?? null,
            startedAt: i.startedAt ? new Date(i.startedAt) : null,
            restartCount: i.restartCount,
            startFails: i.startFails ?? null,
            lastExitCode: i.lastExitCode ?? null,
            lastSignal: i.lastSignal || undefined,
            daemon: i.daemon || undefined,
            runId: i.runId || undefined,
        })),
    };
}

// approxTotalFromPage approximates a "total rows" count for pagination UIs
// that need one but the backing endpoint doesn't return it. Returns the
// known offset+page when fewer than `limit` rows came back (last page),
// otherwise overestimates by 1 to signal "more available".
export function approxTotalFromPage(rows: number, limit: number, offset: number): number {
    return rows < limit ? offset + rows : offset + rows + 1;
}
