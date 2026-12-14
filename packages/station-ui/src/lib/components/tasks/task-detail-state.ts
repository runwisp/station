import { pickFields, snapshotFields } from "../../utils/detail-state.js";
import { canonPatch } from "./env-rows.js";
import type { SecretPatch, Task, TaskSchedule } from "./types.js";

/** What a task's editor tabs edit; secretPatch is the unsaved changes to its secrets. */
export type TaskEditFields = TaskFields & { secretPatch?: SecretPatch };

type TaskFields = Pick<
    Task,
    | "name"
    | "group"
    | "description"
    | "script"
    | "kind"
    | "distribution"
    | "catchUp"
    | "maxCatchUpRuns"
    | "jitter"
    | "concurrencyLimit"
    | "timeout"
    | "concurrencyBehavior"
    | "maxQueueSize"
    | "restartPolicy"
    | "maxRetries"
    | "retryDelay"
    | "retryBackoff"
    | "env"
    | "gracefulStop"
    | "logMaxSize"
    | "logOnFull"
    | "logStorage"
    | "failures"
    | "instances"
    | "autostart"
    | "restartDelay"
    | "restartBackoff"
    | "backoffResetAfter"
    | "retentionInterval"
    | "retentionRuns"
>;

// Grouped by the editor's three tabs so the dirty indicators light the right
// tab. Definition = identity + what/where; Scheduling = the catch-up recovery
// knobs (the schedule list itself is tracked separately, as it isn't a flat
// form field); Runtime = how it behaves once running.
export const DEFINITION_KEYS = [
    "name",
    "group",
    "description",
    "script",
    "kind",
    "distribution",
] as const satisfies readonly (keyof TaskEditFields)[];

export const SCHEDULING_KEYS = [
    "catchUp",
    "maxCatchUpRuns",
    "jitter",
] as const satisfies readonly (keyof TaskEditFields)[];

export const RUNTIME_KEYS = [
    "concurrencyLimit",
    "timeout",
    "concurrencyBehavior",
    "maxQueueSize",
    "restartPolicy",
    "maxRetries",
    "retryDelay",
    "retryBackoff",
    "env",
    "secretPatch",
    "gracefulStop",
    "logMaxSize",
    "logOnFull",
    "logStorage",
    "failures",
    "instances",
    "autostart",
    "restartDelay",
    "restartBackoff",
    "backoffResetAfter",
    "retentionInterval",
    "retentionRuns",
] as const satisfies readonly (keyof TaskEditFields)[];

export const EDIT_FIELD_KEYS = [
    ...DEFINITION_KEYS,
    ...SCHEDULING_KEYS,
    ...RUNTIME_KEYS,
] as const satisfies readonly (keyof TaskEditFields)[];

/** The form a saved task loads as; nothing changed in its secrets yet. */
export const pickTaskEditFields = (task: Task): TaskEditFields => ({
    ...pickFields(
        task,
        EDIT_FIELD_KEYS.filter((k): k is keyof TaskFields => k !== "secretPatch"),
    ),
    secretPatch: {},
});

export const createTaskDefinitionSnapshot = (form: TaskEditFields): string =>
    snapshotFields(form, DEFINITION_KEYS);
export const createTaskSchedulingSnapshot = (form: TaskEditFields): string =>
    snapshotFields(form, SCHEDULING_KEYS);
// The patch by canonPatch: its key order is the rows', and empty equals none.
export const createTaskRuntimeSnapshot = (form: TaskEditFields): string =>
    JSON.stringify({
        ...pickFields(form, RUNTIME_KEYS),
        secretPatch: canonPatch(form.secretPatch),
    });

/**
 * The form as a local draft keeps it: never a secret's value. A draft with
 * one keeps the saved env and secrets instead, so the two stay consistent.
 */
export function draftSafeForm(form: TaskEditFields, task: Task): TaskEditFields {
    const patch = form.secretPatch ?? {};
    if (!Object.values(patch).some((e) => e && "value" in e)) return form;
    return { ...form, env: task.env, secretPatch: {} };
}

export function normalizeTaskSchedules(taskSchedules: TaskSchedule[]): TaskSchedule[] {
    return taskSchedules.map((s) => ({
        ...s,
        nextRunAt: s.nextRunAt instanceof Date ? s.nextRunAt.getTime() : s.nextRunAt,
    }));
}

export const createTaskSchedulesSnapshot = (taskSchedules: TaskSchedule[]): string =>
    JSON.stringify(normalizeTaskSchedules(taskSchedules));

export function createTaskEditSnapshot(
    form: TaskEditFields,
    taskSchedules: TaskSchedule[],
): string {
    return JSON.stringify({
        definition: createTaskDefinitionSnapshot(form),
        scheduling: createTaskSchedulingSnapshot(form),
        runtime: createTaskRuntimeSnapshot(form),
        schedules: createTaskSchedulesSnapshot(taskSchedules),
    });
}
