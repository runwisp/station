import { getContext, setContext } from "svelte";
import { formatBytes, formatDurationExact } from "@runwisp/ui/utils/format.js";
import { taskParams } from "./params.js";
import type { SecretPatch, TaskCopy, TaskParam } from "./types.js";
import type { RunnerDrafts } from "./runner-drafts.svelte.js";

/**
 * What the per-field "Overridden" marks of a runwisp.toml task read. Set by
 * the task detail page; absent (create page, Station tasks) means no marks.
 */
interface TaskOverrides {
    /** The task comes from runwisp.toml (TaskDTO.source === "toml"). */
    readonly toml: boolean;
    /** Override keys (TaskDTO.overriddenFields) currently pinned. */
    readonly fields: string[];
    /** The runwisp.toml value behind each pinned key (TaskDTO.tomlValues). */
    readonly values: Record<string, unknown>;
    /** Reset the keys to their runwisp.toml value; undefined = read-only. */
    readonly reset?: (fields: string[]) => Promise<void>;
    /** The task's copies on other runners, for the "Mixed" marks. */
    readonly scope?: CopyScope;
}

/** What a field's "Mixed" mark and the rename hint read, on a task on several runners. */
interface CopyScope {
    /** Every copy, by runner. */
    readonly copies: TaskCopy[];
    /** The runners picked, the one on screen first. */
    readonly selected: string[];
    readonly select: (runnerIds: string[]) => void;
    readonly drafts: RunnerDrafts;
    /** Edits are off (read-only viewer). */
    readonly readonly: boolean;
    /** The task's saved name. */
    readonly name: string;
}

/** The runners by id, or "all N runners" when that is every one of total. */
export function runnerNames(runners: (string | TaskCopy)[], total: number): string {
    const ids = runners.map((r) => (typeof r === "string" ? r : r.runnerId));
    return ids.length === total && total > 1 ? `all ${total} runners` : ids.join(", ");
}

const KEY = Symbol("task-overrides");

export const setTaskOverrides = (o: TaskOverrides) => setContext(KEY, o);
export const getTaskOverrides = () => getContext<TaskOverrides | undefined>(KEY);

/**
 * Human labels for the override keys (the JSON field names the dashboard
 * PATCHes). An unmapped key renders raw, so a newer server field still shows.
 */
const OVERRIDE_LABELS: Record<string, string> = {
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
    warnAfter: "Warn after",
    env: "Environment",
    secretPatch: "Secrets",
    gracefulStop: "Graceful stop",
    logMaxSize: "Log max size",
    logOnFull: "Log overflow policy",
    priority: "Priority",
    script: "Script",
    enabled: "Enabled",
    inputDefinition: "Parameters",
    inputValues: "Parameter values",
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
    name: "Name",
    kind: "Kind",
    logStorage: "Log storage",
    defaultInput: "Parameter values",
    retentionRuns: "Runs kept",
    retentionInterval: "Runs kept for",
    triggers: "Triggers",
};

export const overrideLabel = (key: string) => OVERRIDE_LABELS[key] ?? key;

const MS_FIELDS = new Set([
    "timeout",
    "warnAfter",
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
    // The form's own name for inputValues, as JSON.
    if (key === "defaultInput") return formatTomlValue("inputValues", JSON.parse(String(value)));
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
    // Names only: a secret's value never shows.
    if (key === "secretPatch" && typeof value === "object") {
        const entries = Object.entries(value as SecretPatch);
        if (entries.length === 0) return "no change";
        return entries
            .map(([k, e]) =>
                e === null
                    ? `${k} removed`
                    : "copyFrom" in e
                      ? `${k} from ${e.copyFrom}`
                      : `${k} set`,
            )
            .join(", ");
    }
    if (key === "inputDefinition" && typeof value === "object") {
        const params = taskParams({ inputDefinition: value as Record<string, TaskParam> });
        if (params.length === 0) return "none";
        return params
            .map(
                ([name, p]) =>
                    name +
                    (p.required ? "*" : "") +
                    (p.default === undefined ? "" : `=${p.default}`) +
                    (p.choices?.length ? ` (${p.choices.join("|")})` : ""),
            )
            .join(", ");
    }
    if ((key === "env" || key === "inputValues") && typeof value === "object") {
        const entries = Object.entries(value as Record<string, string>);
        return entries.length ? entries.map(([k, v]) => `${k}=${v}`).join(", ") : "none";
    }
    return JSON.stringify(value);
}
