import { pickFields, snapshotFields } from "../../utils/detail-state.js";
import type { Task, TaskSchedule } from "./types.js";

export type TaskEditFields = Pick<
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

export const pickTaskEditFields = (task: Task): TaskEditFields => pickFields(task, EDIT_FIELD_KEYS);

export const createTaskDefinitionSnapshot = (form: TaskEditFields): string =>
    snapshotFields(form, DEFINITION_KEYS);
export const createTaskSchedulingSnapshot = (form: TaskEditFields): string =>
    snapshotFields(form, SCHEDULING_KEYS);
export const createTaskRuntimeSnapshot = (form: TaskEditFields): string =>
    snapshotFields(form, RUNTIME_KEYS);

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
