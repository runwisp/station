import type { ConcurrencyBehavior, SecretRef, ServiceStatus } from "../tasks/types.js";

export type { ConcurrencyBehavior };

export interface Runner {
    id: string;
    enabled: boolean | null;
    concurrencyLimit: number | null;
    updatedAt: Date | string;
    /** When the newest connection closed (or opened, while open); unset until it has connected. */
    lastSeenAt?: Date | string;
    /** When the runner's first still-valid token expires; unset without one. */
    tokenExpiresAt?: Date | string;
    /** Why the newest connection closed; unset while open or unknown. */
    closeReason?: RunnerCloseReason;
    /** When a daemon last tried an expired token of the runner, since it was last seen. */
    expiredTokenAt?: Date | string;
    status: "active" | "offline" | "disabled";
    activeConnections: number;
    /** false = its daemon only runs its own runwisp.toml tasks; null = unknown. */
    stationDispatch?: boolean | null;
    /** Daemon version of a live connection, when one is connected. */
    version?: string;
    /** Newest live heartbeat, while a daemon is connected. */
    lastHeartbeat?: Date | string;
    taskCount?: number;
    /** Host snapshot of the newest live connection; null while offline. */
    system?: RunnerSystemStats | null;
    /** The runner's variables (its own page only). */
    env?: Record<string, string> | null;
    /** The runner's saved secrets, by name (its own page only). */
    secrets?: SecretRef[];
    /** What its newest connection advertised (its own page only); null until it has connected. */
    capabilities?: RunnerCapabilities | null;
}

export type RunnerCloseReason =
    "stopped" | "heartbeat-lost" | "token-expired" | "token-revoked" | "lost";

export interface BackendCapability {
    available: boolean;
    reason?: string;
}

export interface RunnerCapabilities {
    shell: BackendCapability;
    container: BackendCapability;
    http: BackendCapability;
    config: BackendCapability;
    /** Absent for runners whose capabilities predate it: unknown. */
    compose?: BackendCapability;
    /** Whether the daemon takes secrets; absent: unknown. */
    secrets?: BackendCapability;
}

export interface RunnerConnection {
    id: string;
    runnerId?: string;
    fingerprint: string | null;
    agentVersion: number | string | null;
    ip?: string;
    concurrencyLimit: number | null;
    capabilities?: RunnerCapabilities | null;
    connectedAt: Date | string;
    lastHeartbeat?: Date | string;
    activeRuns?: number;
}

// RunnerSystemStats is the runner's latest live host snapshot, reported on the
// heartbeat. Volatile fields reflect the instant the daemon built the
// heartbeat; reportedAt is when the Station recorded it (the freshness anchor).
export interface RunnerSystemStats {
    /** The live connection this snapshot came from. */
    connectionId?: string;
    /** The daemon's configured name, when it set one. */
    instanceName?: string;
    cpuUsage: number;
    memUsage: number;
    memTotal: number;
    memUsed: number;
    cpuCores: number;
    uptime: string;
    version: string;
    host: string;
    os: string;
    arch: string;
    reportedAt: Date | string;
}

/** A runner's live tasks summed up by the station, for its page. */
export interface RunnerTaskCounts {
    total: number;
    disabled: number;
    /** Tasks whose newest run failed. */
    failing: number;
    /** Services with an instance up. */
    runningServices: number;
    /** Runs waiting to be sent to the runner. */
    queued: number;
}

export interface RunnerTask {
    id: string;
    name: string;
    /** See Task.displayName. */
    displayName: string;
    distribution: "load-balanced" | "fan-out";
    /** Disabled: no scheduled or triggered runs; Run now still works. */
    enabled: boolean;
    /**
     * Latest-run projection, folded in by the tasks-list read path (mirrors
     * nextRunAt). Absent when the task has never run. Drives the "Task activity"
     * table's status/when/duration columns and its failing-first sort.
     */
    lastRunStatus?: string;
    lastRunAt?: Date | string;
    lastRunDurationMs?: number;
    lastRunId?: string;
    /** Declares parameters: Run now opens the task page to ask for their values. */
    hasParams?: boolean;
    /** Services show their supervisor state, not a last run. */
    kind?: "task" | "service";
    serviceStatus?: ServiceStatus | null;
}

/**
 * A currently-open WS connection from the live connection registry, via
 * GET .../connections/live. `lastHeartbeat` is the freshness anchor for the
 * "Connected" / "last seen Xs ago" indicator. This is live state, distinct
 * from the durable RunnerConnection audit row.
 */
export interface RunnerLiveConnection {
    connectionId: string;
    agentVersion?: string;
    connectedAt: Date | string;
    lastHeartbeat: Date | string;
    /** Whether a restart from Station reaches this daemon, and why not. */
    restart?: { available: boolean; reason?: string };
}

export interface RunnerToken {
    hash: string;
    hint: string;
    createdAt: Date | string;
    lastUsedAt?: Date | string | null;
    expiresAt?: Date | string | null;
    /** Who minted it; absent for older tokens or a deleted user. */
    createdByName?: string;
}
