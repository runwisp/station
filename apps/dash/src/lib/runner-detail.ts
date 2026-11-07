import { apiClient } from "#lib/api/client.js";
import { unwrap } from "#lib/api/errors.js";
import {
    activeRunnerConnections,
    toLiveConnection,
    toRunner,
    toRunnerTask,
    toRunnerToken,
} from "#lib/api/mappers.js";
import { savedPageSize } from "@runwisp/station-ui";
import type {
    CursorPage,
    Runner,
    RunnerConnection,
    RunnerLiveConnection,
    RunnerSystemStats,
    RunnerTask,
    RunnerTaskCounts,
    RunnerToken,
} from "@runwisp/station-ui";

export interface RunnerDetail {
    runner: Runner;
    activeConnections: RunnerConnection[];
    liveConnections: RunnerLiveConnection[];
    /** One entry per live daemon, newest first. */
    daemonStats: RunnerSystemStats[];
    activeTokens: RunnerToken[];
    activeTasks: RunnerTask[];
    /** The task activity page's cursor; null without tasks.read. */
    tasksPage: CursorPage | null;
    taskCounts: RunnerTaskCounts;
}

// fetchRunnerDetail reads a runner with its connections, vitals, tokens and
// one page of its tasks (tasksAfter: that page's cursor).
export async function fetchRunnerDetail(
    orgId: string,
    runnerId: string,
    opts: {
        canManageTokens: boolean;
        canReadTasks: boolean;
        tasksAfter?: string;
        tasksLimit?: number;
    },
): Promise<RunnerDetail> {
    const path = { orgId, runnerId };
    const [runnerRes, connsRes, liveRes, statsRes, tokensRes, tasksRes] = await Promise.all([
        apiClient.GET("/api/v1/orgs/{orgId}/runners/{runnerId}", { params: { path } }).then(unwrap),
        apiClient
            .GET("/api/v1/orgs/{orgId}/runners/{runnerId}/connections", {
                // The open ones: what the daemon cards and load show.
                params: { path, query: { open: true, limit: 200 } },
            })
            .then(unwrap),
        // Live registry state; drives the "Connected" /
        // "last seen Xs ago" freshness label on each connection card.
        apiClient
            .GET("/api/v1/orgs/{orgId}/runners/{runnerId}/connections/live", { params: { path } })
            .then((res) => (res.data ? res.data : null))
            .catch(() => null),
        // Latest heartbeat system snapshot from the live registry,
        // absent when the runner is offline or its daemon predates
        // heartbeat metrics.
        apiClient
            .GET("/api/v1/orgs/{orgId}/runners/{runnerId}/system", { params: { path } })
            .then((res) => (res.data ? res.data : null))
            .catch(() => null),
        // Listing tokens needs runners.manage.tokens; a read-only member's
        // 403 would otherwise bounce the whole page to /forbidden.
        opts.canManageTokens
            ? apiClient
                  // Newest first. Minting drops a runner's expired
                  // tokens and caps it at 100, so this is all of them.
                  .GET("/api/v1/orgs/{orgId}/runners/{runnerId}/tokens", {
                      params: { path, query: { limit: 100 } },
                  })
                  .then(unwrap)
            : { tokens: [] },
        // Same for a role with runners.read but not tasks.read.
        opts.canReadTasks
            ? apiClient
                  .GET("/api/v1/orgs/{orgId}/tasks", {
                      params: {
                          path: { orgId },
                          query: {
                              runnerId,
                              sort: "failing",
                              limit: opts.tasksLimit ?? savedPageSize(),
                              after: opts.tasksAfter,
                          },
                      },
                  })
                  .then(unwrap)
            : { tasks: [] },
    ]);

    const activeConnections = activeRunnerConnections(connsRes.connections ?? []);
    return {
        runner: toRunner(runnerRes.runner, activeConnections.length),
        activeConnections,
        liveConnections: (liveRes?.connections ?? []).map(toLiveConnection),
        daemonStats: (statsRes?.daemons ?? []) as RunnerSystemStats[],
        activeTokens: (tokensRes.tokens ?? []).map(toRunnerToken),
        activeTasks: tasksRes.tasks.map(toRunnerTask),
        tasksPage: "nextCursor" in tasksRes ? tasksRes : null,
        taskCounts: runnerRes.tasks,
    };
}
