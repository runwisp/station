import { apiClient } from "#lib/api/client.js";
import { unwrap } from "#lib/api/errors.js";
import { toTaskRunner } from "#lib/api/mappers.js";
import { newestAgentVersion } from "#lib/secrets-blocked.js";
import type { TaskRunner } from "@runwisp/station-ui";

// Up to 20 runners a task can target whose id contains q, each marked online
// when a daemon holds a live socket. The task-create picker searches with it.
export async function listTaskRunners(orgId: string, q = ""): Promise<TaskRunner[]> {
    const res = unwrap(
        await apiClient.GET("/api/v1/orgs/{orgId}/runners", {
            params: { path: { orgId }, query: { q: q.trim() || undefined, limit: 20 } },
        }),
    );
    return res.runners.map((r) => ({ ...toTaskRunner(r), online: r.activeConnections > 0 }));
}

// One runner as a task's page shows it: its settings and whether it is online.
export async function getTaskRunner(orgId: string, runnerId: string): Promise<TaskRunner> {
    const path = { orgId, runnerId };
    const [res, live] = await Promise.all([
        apiClient.GET("/api/v1/orgs/{orgId}/runners/{runnerId}", { params: { path } }).then(unwrap),
        apiClient
            .GET("/api/v1/orgs/{orgId}/runners/{runnerId}/connections/live", { params: { path } })
            .then(unwrap)
            .catch(() => null),
    ]);
    return {
        ...toTaskRunner(res.runner),
        online: live ? live.connections.length > 0 : undefined,
        version: newestAgentVersion(live?.connections ?? []),
    };
}
