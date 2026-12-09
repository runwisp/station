import { getContext, setContext } from "svelte";
import { formatBytes, formatDurationExact } from "@runwisp/ui/utils/format.js";
import type { TaskCopy } from "./types.js";

/**
 * What the per-field "Overridden" marks of a runwisp.toml task read. Set by
 * the task detail page; absent (create page, Station tasks) means no marks.
 */
export interface TaskOverrides {
    /** The task comes from runwisp.toml (TaskDTO.source === "toml"). */
    readonly toml: boolean;
    /** Override keys (TaskDTO.overriddenFields) currently pinned. */
    readonly fields: string[];
    /** The runwisp.toml value behind each pinned key (TaskDTO.tomlValues). */
    readonly values: Record<string, unknown>;
    /** Reset the keys to their runwisp.toml value; undefined = read-only. */
    readonly reset?: (fields: string[]) => Promise<void>;
    /** The task's copies on other runners, for the "Differs" marks. */
    readonly scope?: CopyScope;
}

/** What the "Differs on N runners" marks and the rename hint read. */
export interface CopyScope {
    /** Edits apply to every copy (the All runners scope). */
    readonly all: boolean;
    /** Every copy, the one on screen first. */
    readonly copies: TaskCopy[];
    /** Keys whose value differs between the copies. */
    readonly differs: string[];
    /** Keys whose shown value a save sets on every copy, changed or not. */
    readonly forced: string[];
    /** Marks a key to set on every copy; undefined = read-only. */
    readonly force?: (key: string) => void;
    /** The task's saved name. */
    readonly name: string;
}

/**
 * The copies, other than the one on screen, whose value of any of keys
 * differs from it.
 */
export function differingCopies(scope: CopyScope, keys: string[]): TaskCopy[] {
    const shown = scope.copies[0];
    const ks = keys.filter((k) => scope.differs.includes(k));
    if (!shown || ks.length === 0) return [];
    return scope.copies.slice(1).filter((c) => ks.some((k) => c.values?.[k] !== shown.values?.[k]));
}

const KEY = Symbol("task-overrides");

export const setTaskOverrides = (o: TaskOverrides) => setContext(KEY, o);
export const getTaskOverrides = () => getContext<TaskOverrides | undefined>(KEY);

/**
 * Human labels for the override keys (the JSON field names the dashboard
 * PATCHes). An unmapped key renders raw, so a newer server field still shows.
 */
export const OVERRIDE_LABELS: Record<string, string> = {
    group: "Group",
    description: "Description",
    distribution: "Distribution",
    concurrencyLimit: "Concurrency limit",
    concurrencyBehavior: "Concurrency behavior",
    maxQueueSize: "Max queue size",
    restartPolicy: "Restart policy",
    retryDelay: "Retry delay",
    retryBackoff: "Retry backoff",
    maxRetries: "Max retries",
    timeout: "Timeout",
    env: "Environment",
    gracefulStop: "Graceful stop",
    logMaxSize: "Log max size",
    logOnFull: "Log overflow policy",
    priority: "Priority",
    script: "Script",
    enabled: "Enabled",
    inputDefinition: "Input definition",
    inputValues: "Default input",
    schedules: "Schedules",
    instances: "Instances",
    autostart: "Autostart",
    restartDelay: "Restart delay",
    restartBackoff: "Restart backoff",
    backoffResetAfter: "Backoff reset after",
    catchUp: "Missed runs",
    maxCatchUpRuns: "Max catch-up runs",
    jitter: "Jitter",
    failures: "Counts as failure",
    // Not override keys: fields a task's copies on several runners can
    // differ in (see the task page's runner scope).
    kind: "Kind",
    logStorage: "Log storage",
    retentionRuns: "Runs kept",
    retentionInterval: "Runs kept for",
    triggers: "Triggers",
};

export const overrideLabel = (key: string) => OVERRIDE_LABELS[key] ?? key;

const MS_FIELDS = new Set([
    "timeout",
    "retryDelay",
    "gracefulStop",
    "restartDelay",
    "backoffResetAfter",
    "jitter",
]);

/**
 * Renders a TaskDTO.tomlValues entry for the "runwisp.toml: …" hint under an
 * overridden field; undefined when the server sent none for the key.
 */
export function formatTomlValue(key: string, value: unknown): string | undefined {
    if (value === undefined) return undefined;
    if (value === null || value === "") return "not set";
    if (typeof value === "number") {
        if (MS_FIELDS.has(key)) return formatDurationExact(value);
        if (key === "logMaxSize") return formatBytes(value);
        return String(value);
    }
    if (typeof value === "boolean") return value ? "on" : "off";
    if (typeof value === "string") return value;
    if (key === "schedules" && Array.isArray(value)) {
        if (value.length === 0) return "none";
        return (value as { cron: string; timezone?: string; enabled?: boolean }[])
            .map(
                (s) =>
                    `${s.cron}${s.timezone ? ` (${s.timezone})` : ""}${s.enabled === false ? " paused" : ""}`,
            )
            .join(", ");
    }
    if (key === "env" && typeof value === "object") {
        const entries = Object.entries(value as Record<string, string>);
        return entries.length ? entries.map(([k, v]) => `${k}=${v}`).join(", ") : "none";
    }
    return JSON.stringify(value);
}
