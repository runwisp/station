import { apiClient } from "#lib/api/client.js";
import { unwrap, unwrapVoid } from "#lib/api/errors.js";
import type { TaskChange, TaskChangeCopy } from "./history.js";

/** The changes to the task's copies on the runners, newest first. */
export async function fetchTaskChanges(
    orgId: string,
    taskId: string,
    runnerId: string[],
): Promise<TaskChange[]> {
    const res = unwrap(
        await apiClient.GET("/api/v1/orgs/{orgId}/tasks/{taskId}/changes", {
            params: { path: { orgId, taskId }, query: { runnerId } },
        }),
    );
    return res.changes;
}

/** One change on each of the runners, and what restoring would do there now. */
export async function fetchTaskChange(
    orgId: string,
    taskId: string,
    changeId: string,
    runnerId: string[],
): Promise<TaskChangeCopy[]> {
    const res = unwrap(
        await apiClient.GET("/api/v1/orgs/{orgId}/tasks/{taskId}/changes/{changeId}", {
            params: { path: { orgId, taskId, changeId }, query: { runnerId } },
        }),
    );
    return res.copies;
}

/** Puts the task on the runners back to how it was before the change. */
export async function restoreTaskChange(
    orgId: string,
    taskId: string,
    changeId: string,
    runnerIds: string[],
): Promise<void> {
    unwrapVoid(
        await apiClient.POST("/api/v1/orgs/{orgId}/tasks/{taskId}/changes/{changeId}/restore", {
            params: { path: { orgId, taskId, changeId } },
            body: { runnerIds },
        }),
    );
}
