import { apiClient } from "#lib/api/client.js";
import { unwrap } from "#lib/api/errors.js";
import { toTask } from "#lib/api/mappers.js";
import { getTaskRunner } from "#lib/api/runners.js";
import { parseDate } from "#lib/utils.js";
import type { runListParams } from "#lib/run-query.js";
import type { components } from "#lib/api/schema.js";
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
    const runners = canReadRunners ? [await getTaskRunner(orgId, res.task.task.runnerId)] : [];
    return { ...toCopy(res.task), runners };
}

type TaskWithChildren = components["schemas"]["TaskWithChildrenDTO"];

/** A task with its schedules and triggers, as the task page edits it. */
export type TaskCopyDetail = Omit<TaskDetail, "runners">;

function toCopy(c: TaskWithChildren): TaskCopyDetail {
    const schedules = (c.schedules ?? []).map((s) => ({
        id: s.id,
        cron: s.cron,
        enabled: s.enabled,
        timezone: s.timezone,
        input: s.inputValues == null ? "{}" : JSON.stringify(s.inputValues),
        nextRunAt: parseDate(s.nextRunAt),
    }));
    const task = toTask(c.task, true);
    task.scheduleSummary = schedules.find((s) => s.enabled)?.cron ?? null;
    return { task, schedules, triggers: toTriggers(c.triggers) };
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
    /** Each copy in full, by runner id. */
    details: Record<string, TaskCopyDetail>;
}

export async function fetchTaskCopies(orgId: string, taskId: string): Promise<TaskCopies> {
    const res = unwrap(
        await apiClient.GET("/api/v1/orgs/{orgId}/tasks/{taskId}/runners", {
            params: { path: { orgId, taskId } },
        }),
    );
    return {
        copies: res.tasks.map((c) => ({
            id: c.task.id,
            runnerId: c.task.runnerId,
            lastRunStatus: c.task.lastRunStatus ?? null,
            source: c.task.source,
            enabled: c.task.enabled,
            lastRunAt: c.task.lastRunAt ? new Date(c.task.lastRunAt) : null,
            nextRunAt: c.task.nextRunAt ? new Date(c.task.nextRunAt) : null,
            nextRunTimezone: c.task.nextRunTimezone,
        })),
        details: Object.fromEntries(res.tasks.map((c) => [c.task.runnerId, toCopy(c)])),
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

/** A task's runs, or with copyIds the runs of those copies of it. */
export async function fetchTaskRuns(
    orgId: string,
    taskId: string,
    copyIds: string[] | null,
    query: ReturnType<typeof runListParams>,
) {
    return unwrap(
        copyIds
            ? await apiClient.GET("/api/v1/orgs/{orgId}/runs", {
                  params: { path: { orgId }, query: { ...query, taskId: copyIds } },
              })
            : await apiClient.GET("/api/v1/orgs/{orgId}/tasks/{taskId}/runs", {
                  params: { path: { orgId, taskId }, query },
              }),
    );
}
