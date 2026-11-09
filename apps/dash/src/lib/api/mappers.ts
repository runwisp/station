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
        status: deriveRunnerStatus(r.enabled, activeConnections),
        activeConnections,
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
        runnerId: t.runnerId,
        kind: t.kind,
        distribution: t.distribution as TaskRow["distribution"],
        source: t.source,
        enabled: t.enabled,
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
    };
}

