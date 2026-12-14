import { apiClient } from "#lib/api/client.js";
import { toastError, unwrap, unwrapVoid } from "#lib/api/errors.js";
import {
    CLEARABLE,
    serializeSchedules,
    serializeSecretPatch,
    serializeTaskPayload,
} from "#lib/api/mappers.js";
import { toTriggers } from "#lib/task-detail.js";
import { parseJsonRecord, parseJsonStringRecord } from "#lib/utils.js";
import type { SecretPatch, Task, TaskSchedule, TaskTrigger } from "@runwisp/station-ui";
import { groupPatch, samePatches, type TaskBody } from "#lib/task-group.js";

// The task page's writes. Each throws on a non-2xx, so the page's save flow
// reports the failure and keeps its unsaved state instead of looking saved.

/** The task form as the page saves it: the task, its schedules and its secrets' changes. */
type Edited = Task & { taskSchedules: TaskSchedule[]; secretPatch?: SecretPatch };

/** The PATCH body that saves the task form and its schedules. */
export function taskBody(updatedTask: Edited) {
    // No script: a runwisp.toml task running its TOML's command; leave it be.
    const parsedScript = updatedTask.script ? parseJsonRecord(updatedTask.script) : undefined;
    // The form doesn't edit defaultInput; it round-trips from the loaded
    // task so the saved input is kept.
    const parsedInput = parseJsonStringRecord(updatedTask.defaultInput);
    const schedules = serializeSchedules(updatedTask.taskSchedules);
    return {
        ...serializeTaskPayload(updatedTask, parsedScript, parsedInput, schedules),
        enabled: updatedTask.enabled,
        secrets: serializeSecretPatch(updatedTask.secretPatch),
        // An omitted field is left unchanged, so an emptied input
        // has to be cleared by name.
        clear: CLEARABLE.filter((k) => updatedTask[k] == null),
    };
}

/** Saves the task form and its schedules. */
export async function saveTask(orgId: string, taskId: string, updatedTask: Edited): Promise<void> {
    unwrapVoid(
        await apiClient.PATCH("/api/v1/orgs/{orgId}/tasks/{taskId}", {
            params: { path: { orgId, taskId } },
            body: taskBody(updatedTask),
        }),
    );
}

/** Only `enabled` goes out, so pending form edits are neither saved nor lost. */
export async function setTaskEnabled(orgId: string, taskId: string, enabled: boolean) {
    unwrapVoid(
        await apiClient.PATCH("/api/v1/orgs/{orgId}/tasks/{taskId}", {
            params: { path: { orgId, taskId } },
            body: { enabled },
        }),
    );
}

/** Replaces the task's triggers; returns them as saved. */
export async function saveTriggers(
    orgId: string,
    taskId: string,
    next: TaskTrigger[],
): Promise<TaskTrigger[]> {
    const res = unwrap(
        await apiClient.PATCH("/api/v1/orgs/{orgId}/tasks/{taskId}", {
            params: { path: { orgId, taskId } },
            body: {
                triggers: next.map((t) => ({
                    targetTaskId: t.targetTaskId,
                    condition: t.condition,
                })),
            },
        }),
    );
    return toTriggers(res.task.triggers, next);
}

/** Deletes the task; a failure is toasted and re-thrown, so a confirm stays open. */
export async function deleteTask(orgId: string, taskId: string): Promise<void> {
    try {
        unwrapVoid(
            await apiClient.DELETE("/api/v1/orgs/{orgId}/tasks/{taskId}", {
                params: { path: { orgId, taskId } },
            }),
        );
    } catch (err) {
        toastError(err, "Couldn't delete the task.");
        throw err;
    }
}

// A task on several runners: one edit to the task's copy on each listed runner.

type Edit = Partial<TaskBody> & {
    triggers?: { targetTaskId: string; condition: TaskTrigger["condition"] }[];
};

async function patchRunners(orgId: string, taskId: string, runnerIds: string[], edit: Edit) {
    return unwrap(
        await apiClient.PATCH("/api/v1/orgs/{orgId}/tasks/{taskId}/runners", {
            params: { path: { orgId, taskId } },
            body: { runnerIds, ...edit },
        }),
    );
}

/**
 * Saves each runner's edit, sending only the fields it changed there.
 * Runners with the same changes share a request; one at a time, so a
 * failure leaves the rest unsaved, with their edits kept.
 */
export async function saveOnRunners(
    orgId: string,
    taskId: string,
    edits: { runnerId: string; saved: Edited; edited: Edited }[],
): Promise<void> {
    const patches = edits
        .map((e) => ({
            runnerId: e.runnerId,
            patch: groupPatch(taskBody(e.saved), taskBody(e.edited)),
        }))
        .filter((e) => Object.keys(e.patch).length > 0);
    for (const g of samePatches(patches)) await patchRunners(orgId, taskId, g.runnerIds, g.patch);
}

/** Enables or disables the listed runners' copies; pending form edits are neither saved nor lost. */
export async function setEnabledOnRunners(
    orgId: string,
    taskId: string,
    runnerIds: string[],
    enabled: boolean,
): Promise<void> {
    await patchRunners(orgId, taskId, runnerIds, { enabled });
}

/**
 * Sets the same triggers on the listed runners' copies; a target on taskId's runner stands
 * for the task of that name on each runner.
 */
export async function saveTriggersOnRunners(
    orgId: string,
    taskId: string,
    runnerIds: string[],
    next: TaskTrigger[],
): Promise<void> {
    await patchRunners(orgId, taskId, runnerIds, {
        triggers: next.map((t) => ({ targetTaskId: t.targetTaskId, condition: t.condition })),
    });
}
