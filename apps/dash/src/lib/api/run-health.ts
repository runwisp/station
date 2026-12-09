import { apiClient } from "#lib/api/client.js";
import { unwrap } from "#lib/api/errors.js";
import type { RunHealth } from "@runwisp/station-ui";

/**
 * How some tasks' (one task's copies on its runners) or one runner's runs
 * went over the last 7 days, for its page. null when it can't be read: the
 * line just hides.
 */
export async function fetchRunHealth(
    orgId: string,
    of: { taskId: string[] } | { runnerId: string; excludeServices: boolean },
): Promise<RunHealth | null> {
    try {
        const { summary: s } = unwrap(
            await apiClient.GET("/api/v1/orgs/{orgId}/runs/summary", {
                params: { path: { orgId }, query: { ...of, windowHours: 168 } },
            }),
        );
        return {
            lastSuccessAt: s.lastSuccessAt ? new Date(s.lastSuccessAt) : null,
            successRate: s.successRate ?? null,
            medianSuccessMs: s.medianSuccessDurationMs ?? null,
        };
    } catch {
        return null;
    }
}
