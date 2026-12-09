import { apiClient } from "#lib/api/client.js";
import { unwrap } from "#lib/api/errors.js";
import { toTask } from "#lib/api/mappers.js";
import { getTaskRunner } from "#lib/api/runners.js";
import { parseDate } from "#lib/utils.js";
import { formatTomlValue } from "@runwisp/station-ui";
import { taskRef } from "@runwisp/station-common";
import type {
    Task,
    TaskCopy,
    TaskRunner,
    TaskSchedule,
    TaskTrigger,
    TaskTriggerCondition,
} from "@runwisp/station-ui";

export interface TaskDetail {
    task: Task;
    schedules: TaskSchedule[];
    triggers: TaskTrigger[];
    /** The task's runner; empty without runners.read. */
    runners: TaskRunner[];
}

// fetchTaskDetail reads a task with its schedules, triggers and runner. A
// role with tasks.read but not runners.read still sees the task; only the
// runner type falls back to its default.
export async function fetchTaskDetail(
    orgId: string,
    taskId: string,
    canReadRunners: boolean,
): Promise<TaskDetail> {
    const res = unwrap(
        await apiClient.GET("/api/v1/orgs/{orgId}/tasks/{taskId}", {
            params: { path: { orgId, taskId } },
        }),
    );
    const t = res.task.task;
    const runners = canReadRunners ? [await getTaskRunner(orgId, t.runnerId)] : [];
    const schedules = (res.task.schedules ?? []).map((s) => ({
        id: s.id,
        cron: s.cron,
        enabled: s.enabled,
        timezone: s.timezone,
        input: s.inputValues == null ? "{}" : JSON.stringify(s.inputValues),
        nextRunAt: parseDate(s.nextRunAt),
    }));
    const task = toTask(t, true);
    task.scheduleSummary = schedules.find((s) => s.enabled)?.cron ?? null;
    return { task, schedules, triggers: toTriggers(res.task.triggers), runners };
}

// An update's answer leaves the target names out; they carry over from
// the triggers already on screen.
export function toTriggers(
    list: { targetTaskId: string; condition: string; targetName?: string }[] | null | undefined,
    known: TaskTrigger[] = [],
): TaskTrigger[] {
    return (list ?? []).map((tr) => ({
        targetTaskId: tr.targetTaskId,
        condition: tr.condition as TaskTriggerCondition,
        targetName:
            tr.targetName ?? known.find((k) => k.targetTaskId === tr.targetTaskId)?.targetName,
    }));
}

/** One task on every runner the viewer may read it on, the asked-for copy first. */
export interface TaskCopies {
    copies: TaskCopy[];
    /** Fields whose value differs between the copies. */
    differs: string[];
}

export async function fetchTaskCopies(orgId: string, taskId: string): Promise<TaskCopies> {
    const res = unwrap(
        await apiClient.GET("/api/v1/orgs/{orgId}/tasks/{taskId}/runners", {
            params: { path: { orgId, taskId } },
        }),
    );
    // Each copy's value of the differing fields, as the "Differs" marks show it.
    const valueOf = (c: (typeof res.tasks)[number], key: string): unknown => {
        if (key === "schedules") return c.schedules ?? [];
        if (key === "triggers")
            return (c.triggers ?? []).map((tr) => tr.targetName ?? tr.targetTaskId).join(", ");
        return (c.task as Record<string, unknown>)[key];
    };
    return {
        copies: res.tasks.map((c) => ({
            id: c.task.id,
            runnerId: c.task.runnerId,
            lastRunStatus: c.task.lastRunStatus ?? null,
            source: c.task.source,
            enabled: c.task.enabled,
            values: Object.fromEntries(
                res.differs.map((k) => [k, formatTomlValue(k, valueOf(c, k)) ?? "not set"]),
            ),
        })),
        differs: res.differs,
    };
}

/** The trigger picker's search: one short page of the org's tasks but self. */
export async function searchTaskTargets(
    orgId: string,
    q: string,
    self: string,
): Promise<{ id: string; name: string }[]> {
    const res = unwrap(
        await apiClient.GET("/api/v1/orgs/{orgId}/tasks", {
            params: {
                path: { orgId },
                query: { sort: "name", q: q.trim() || undefined, limit: 20 },
            },
        }),
    );
    // runner/task: the same name can exist on several runners.
    return res.tasks
        .filter((o) => o.id !== self)
        .map((o) => ({ id: o.id, name: taskRef(o.runnerId, o.displayName) }));
}
