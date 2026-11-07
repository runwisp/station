// One page of each list screen (tasks, runs, runners, members, roles, API
// tokens), fetched and mapped the same way by its load (the first page) and
// by the page itself (filter, paging and live refetches).

import { apiClient } from "#lib/api/client.js";
import { toastError, unwrap } from "#lib/api/errors.js";
import { toMemberRole, toRole, toRunnerListItem, toTaskRow, toTaskRun } from "#lib/api/mappers.js";
import { runListParams } from "#lib/run-query.js";
import {
    savedPageSize,
    type ApiToken,
    type MembersListPage,
    type RunQuery,
} from "@runwisp/station-ui";
import { taskRef } from "@runwisp/station-common";
import type { SelectOption, TableQuery } from "@runwisp/ui";
import type { ComponentProps } from "svelte";

/** The page size the list tables start with: the one last picked. */
export const LIST_DEFAULTS = {
    get pageSize() {
        return savedPageSize();
    },
};

const text = (v: unknown) => String(v ?? "").trim() || undefined;

export async function fetchTaskList(
    orgId: string,
    query: TableQuery,
    after: string | undefined,
    showRemoved: boolean,
) {
    const runner = query.values.runner;
    const [taskRes, removedRes, runnerRes] = await Promise.all([
        apiClient
            .GET("/api/v1/orgs/{orgId}/tasks", {
                params: {
                    path: { orgId },
                    query: {
                        limit: query.pageSize,
                        after,
                        sort: query.sortKey === "name" ? ("name" as const) : ("group" as const),
                        dir: query.sortDir ?? "asc",
                        q: text(query.values.q),
                        runnerId: runner && runner !== "all" ? String(runner) : undefined,
                        deleted: showRemoved || undefined,
                    },
                },
            })
            .then(unwrap),
        // The trash: tasks their runner's runwisp.toml dropped. Only its
        // count, for the Removed button.
        apiClient
            .GET("/api/v1/orgs/{orgId}/tasks", {
                params: { path: { orgId }, query: { deleted: true, limit: 1 } },
            })
            .then(unwrap),
        // Only whether there is one, for the empty state.
        apiClient
            .GET("/api/v1/orgs/{orgId}/runners", {
                params: { path: { orgId }, query: { limit: 1 } },
            })
            .then(unwrap),
    ]);
    return {
        ...taskRes,
        tasks: taskRes.tasks.map(toTaskRow),
        removedCount: removedRes.total ?? 0,
        hasRunners: runnerRes.runners.length > 0,
    };
}

export async function fetchRunList(orgId: string, query: RunQuery, after: string | undefined) {
    const res = unwrap(
        await apiClient.GET("/api/v1/orgs/{orgId}/runs", {
            params: {
                path: { orgId },
                query: {
                    ...runListParams(query, after),
                    taskId: query.taskId || undefined,
                    runnerId: query.runnerId || undefined,
                },
            },
        }),
    );
    return { ...res, runs: res.runs.map(toTaskRun) };
}

// The task and runner filter pickers (Runs, Log search) search on the
// station, one short page at a time. A failure toasts and lists nothing.
export async function searchTaskOptions(orgId: string, q: string): Promise<SelectOption[]> {
    try {
        const res = unwrap(
            await apiClient.GET("/api/v1/orgs/{orgId}/tasks", {
                params: { path: { orgId }, query: { q: q || undefined, sort: "name", limit: 20 } },
            }),
        );
        return res.tasks.map((t) => ({ value: t.id, label: taskRef(t.runnerId, t.displayName) }));
    } catch (err) {
        toastError(err, "Couldn't search the tasks.");
        return [];
    }
}

export async function searchRunnerOptions(orgId: string, q: string): Promise<SelectOption[]> {
    try {
        const res = unwrap(
            await apiClient.GET("/api/v1/orgs/{orgId}/runners", {
                params: { path: { orgId }, query: { q: q || undefined, limit: 20 } },
            }),
        );
        return res.runners.map((r) => ({ value: r.id, label: r.id }));
    } catch (err) {
        toastError(err, "Couldn't search the runners.");
        return [];
    }
}

export async function fetchRunnerList(orgId: string, query: TableQuery, after: string | undefined) {
    const status = String(query.values.status ?? "");
    const res = unwrap(
        await apiClient.GET("/api/v1/orgs/{orgId}/runners", {
            params: {
                path: { orgId },
                query: {
                    limit: query.pageSize,
                    after,
                    q: text(query.values.q),
                    status:
                        status === "online" || status === "offline" || status === "disabled"
                            ? status
                            : undefined,
                },
            },
        }),
    );
    return { ...res, runners: res.runners.map(toRunnerListItem) };
}

