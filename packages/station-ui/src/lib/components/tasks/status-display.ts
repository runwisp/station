import { Clock, Zap, CircleCheck, CircleX, Infinity as InfinityIcon } from "@lucide/svelte";
import type { Component } from "svelte";
import { STATION_RUN_STATUSES, type StationRunStatus } from "@runwisp/station-common";
import type {
    RunTrigger,
    ServiceControlAction,
    ServiceDesiredState,
    ServiceStatus,
} from "./types.js";

export interface StatusDisplay {
    label: string;
    statusVariant:
        "running" | "success" | "failed" | "pending" | "paused" | "scheduled" | "cancelled";
    dotColor: string;
    textColor: string;
    loading?: boolean;
}

export const RUN_STATUS: Record<StationRunStatus, StatusDisplay> = {
    ok: {
        label: "Succeeded",
        statusVariant: "success",
        dotColor: "bg-success",
        textColor: "text-on-surface",
    },
    err: {
        label: "Failed",
        statusVariant: "failed",
        dotColor: "bg-danger",
        textColor: "text-danger",
    },
    timeout: {
        label: "Timed out",
        statusVariant: "failed",
        dotColor: "bg-danger",
        textColor: "text-danger",
    },
    // Active runs are teal everywhere (tables, overview, runner page).
    dispatched: {
        label: "Dispatching",
        statusVariant: "running",
        dotColor: "bg-primary",
        textColor: "text-primary",
        loading: true,
    },
    running: {
        label: "Running",
        statusVariant: "running",
        dotColor: "bg-primary",
        textColor: "text-primary",
        loading: true,
    },
    stopping: {
        label: "Stopping",
        statusVariant: "paused",
        dotColor: "bg-warning",
        textColor: "text-warning",
        loading: true,
    },
    pending: {
        label: "Queued",
        statusVariant: "pending",
        dotColor: "bg-on-surface-faint",
        textColor: "text-on-surface-muted",
    },
    skip: {
        label: "Skipped",
        statusVariant: "cancelled",
        dotColor: "bg-on-surface-faint",
        textColor: "text-on-surface-muted",
    },
    crashed: {
        label: "Crashed",
        statusVariant: "failed",
        dotColor: "bg-danger",
        textColor: "text-danger",
    },
    // Stopped by hand: neutral, as on the overview and runner page.
    stopped: {
        label: "Stopped",
        statusVariant: "cancelled",
        dotColor: "bg-on-surface-faint",
        textColor: "text-on-surface-muted",
    },
};

function isStationRunStatus(value: string): value is StationRunStatus {
    return (STATION_RUN_STATUSES as readonly string[]).includes(value);
}

export function getStatusDisplay(status: string | null | undefined): StatusDisplay {
    if (status && isStationRunStatus(status)) {
        return RUN_STATUS[status];
    }
    return {
        label: status || "Unknown",
        statusVariant: "pending",
        dotColor: "bg-on-surface-faint",
        textColor: "text-on-surface-muted",
    };
}

// Human-readable copy for a run's `endReason`. Keyed off the backend's
// domain.EndReason values (apps/backend/internal/domain/execution.go). The
// optional `detail` is folded into reasons that carry one (e.g. a daemon's
// rejection message). Unknown reasons fall through to a sentence-cased form so
// a newly-added backend reason still reads sensibly before this map catches up.
const END_REASON_TEXT: Record<string, string> = {
    "queue-limit": "Dropped because the task's queue was full",
    "concurrency-limit": "Skipped or stopped by the task's concurrency limit",
    "connection-lost": "The runner disconnected while it was running",
    "manual-stop": "Stopped by hand",
    timeout: "Ran past its time limit",
    crashed: "The process died unexpectedly",
    abandoned: "The runner never confirmed it ended",
    "dispatch-timeout": "The runner never confirmed it",
    rejected: "The runner refused to run it",
    superseded: "Not needed: the run it retried was still running",
    "task-disabled": "The task was disabled or removed before it started",
    "start-failed": "The process couldn't start",
    "log-overflow": "Its output passed the log size limit",
    unhealthy: "Stopped by its health check",
    "daemon-stopped": "The runner shut down while it was running",
    missed: "The runner was down when it was due",
    "dst-skipped": "Its time came round twice when the clocks went back",
    unknown: "Ended for an unknown reason",
};

export function getEndReasonText(
    reason: string | null | undefined,
    detail?: string | null,
): string {
    if (!reason) return "";
    const base =
        END_REASON_TEXT[reason] ??
        reason.replace(/[-_]/g, " ").replace(/^\w/, (c) => c.toUpperCase());
    const trimmed = detail?.trim();
    // Only the daemon-driven `rejected` reason carries a useful free-text
    // detail; for the rest the detail is internal noise, so suppress it.
    if (reason === "rejected" && trimmed) return `${base}: ${trimmed}`;
    return base;
}

// Plain-language meaning of the exit codes users hit most, so "Failed, exit
// 127" says what went wrong. Signals arrive as 128 + signal number.
const EXIT_CODE_TEXT: Record<number, string> = {
    124: "Timed out (killed by timeout)",
    126: "Command found but not executable (permission denied?)",
    127: "Command not found",
    130: "Interrupted (SIGINT)",
    137: "Killed (SIGKILL), often for running out of memory",
    139: "Crashed (segmentation fault)",
    143: "Terminated (SIGTERM)",
};

export function getExitCodeText(code: number | null | undefined): string | undefined {
    return code == null ? undefined : EXIT_CODE_TEXT[code];
}

// Only the numbers Linux and macOS agree on: 7, 10 and 12 differ between them,
// so those (and any other) show as a bare number.
const SIGNAL_NAMES: Record<number, string> = {
    1: "SIGHUP",
    2: "SIGINT",
    3: "SIGQUIT",
    4: "SIGILL",
    5: "SIGTRAP",
    6: "SIGABRT",
    8: "SIGFPE",
    9: "SIGKILL",
    11: "SIGSEGV",
    13: "SIGPIPE",
    14: "SIGALRM",
    15: "SIGTERM",
};

/** "SIGKILL (9)", or "signal 42" for a number without a portable name. */
export function signalLabel(signal: number): string {
    const name = SIGNAL_NAMES[signal];
    return name ? `${name} (${signal})` : `signal ${signal}`;
}

// The supervisor reports "running" between crashes, so a crash loop looks
// healthy. Daemons that report startFails (failed starts in a row since the
// instance last ran healthy, operator stops and restarts not counted) say it
// directly: any is a crash loop. Returns the worst instance's count and last
// exit, or null when nothing is crashing.
//
// Older daemons only send restartCount, which counts operator restarts too, so
// they fall back to a guess: restarting now, or back from a non-zero exit less
// than 5 minutes ago. Exit -1 is a signal kill, which is also what an operator
// stop or restart looks like, so it only counts while the instance is stuck
// restarting over and over (an OOM loop, say).
const CRASH_WINDOW_MS = 5 * 60_000;
const SIGNAL_KILL = -1;
const SIGNAL_KILL_LOOP = 3;
function instanceCrashing(i: ServiceStatus["instances"][number], now: number): boolean {
    if (i.startFails != null) return i.startFails > 0;
    if (i.lastExitCode === SIGNAL_KILL)
        return i.state === "restarting" && i.restartCount >= SIGNAL_KILL_LOOP;
    return (
        i.state === "restarting" ||
        (i.restartCount > 0 &&
            i.lastExitCode != null &&
            i.lastExitCode !== 0 &&
            (!i.startedAt || now - i.startedAt.getTime() < CRASH_WINDOW_MS))
    );
}
export function serviceCrashLoop(
    status: ServiceStatus,
    now = Date.now(),
): {
    restarts: number;
    exit: number | null;
    exitText: string | undefined;
    instance: number;
} | null {
    const hits = status.instances.filter((i) => instanceCrashing(i, now));
    if (!hits.length) return null;
    const count = (i: (typeof hits)[number]) => i.startFails ?? i.restartCount;
    const worst = hits.reduce((a, b) => (count(b) > count(a) ? b : a));
    return {
        restarts: count(worst),
        exit: worst.lastExitCode ?? null,
        exitText: getExitCodeText(worst.lastExitCode),
        instance: worst.index,
    };
}

// A service's live state from its supervisor snapshot; crash loops read
// as Crashing even while the supervisor says running between restarts.
// With no snapshot, an offline runner is the likely reason, so say so.
// statusVariant is for the page header's status chip.
export function serviceListState(
    st: ServiceStatus | null | undefined,
    runnerOffline = false,
): {
    label: string;
    tone: string;
    dot: string;
    statusVariant: StatusDisplay["statusVariant"];
} {
    if (!st)
        return {
            label: runnerOffline ? "Runner offline" : "No status yet",
            tone: "text-on-surface-muted",
            dot: "bg-outline-hover",
            statusVariant: "paused",
        };
    const counts = `${st.runningInstances}/${st.desiredInstances}`;
    const loop = serviceCrashLoop(st);
    if (loop && st.state !== "stopped" && st.state !== "fatal")
        return {
            // A clean exit isn't a crash: the process keeps quitting on its own.
            label: loop.exit === 0 ? "Exits too soon" : "Crashing",
            tone: "text-warning",
            dot: "bg-warning",
            statusVariant: "pending",
        };
    switch (st.state) {
        case "running":
            return {
                label: `Running ${counts}`,
                tone: "text-on-surface",
                dot: "bg-success",
                statusVariant: "success",
            };
        case "degraded":
            return {
                label: `Degraded ${counts}`,
                tone: "text-warning",
                dot: "bg-warning",
                statusVariant: "pending",
            };
        case "fatal":
            return {
                label: "Fatal",
                tone: "text-danger",
                dot: "bg-danger",
                statusVariant: "failed",
            };
        default:
            return {
                label: "Stopped",
                tone: "text-on-surface-muted",
                dot: "bg-on-surface-faint",
                statusVariant: "cancelled",
            };
    }
}

// The service controls worth showing now. Start while not every instance is
// up; Restart while any is; Stop while any is up or the daemon is still trying
// (a crash loop, a fatal service: Stop records that it should stay down). With
// no snapshot (runner offline, nothing reported) the station still stores the
// wish: offer the opposite of it.
export function serviceActions(
    st: ServiceStatus | null | undefined,
    desired?: ServiceDesiredState,
): ServiceControlAction[] {
    if (!st) return desired === "stopped" ? ["start"] : ["stop"];
    const up = st.runningInstances > 0;
    const allUp = st.state === "running" && st.runningInstances >= st.desiredInstances;
    const actions: ServiceControlAction[] = [];
    if (!allUp) actions.push("start");
    if (up) actions.push("restart");
    if (up || (st.state !== "stopped" && desired !== "stopped")) actions.push("stop");
    return actions;
}

export interface TriggerDisplay {
    label: string;
    icon: Component;
}

export const TRIGGER_DISPLAY: Record<RunTrigger, TriggerDisplay> = {
    schedule: { label: "Scheduled", icon: Clock },
    manual: { label: "Manual", icon: Zap },
    success: { label: "On success", icon: CircleCheck },
    failure: { label: "On failure", icon: CircleX },
    service: { label: "Service", icon: InfinityIcon },
};

/** A run's trigger label. A service run past its first instance names it,
 *  counted from 1 ("Service · instance 2"); most services run one, so the
 *  first stays plain "Service". */
export function triggerLabel(run: { trigger: RunTrigger; instance?: number | null }): string {
    const label = TRIGGER_DISPLAY[run.trigger]?.label ?? run.trigger;
    return run.instance ? `${label} · instance ${run.instance + 1}` : label;
}
