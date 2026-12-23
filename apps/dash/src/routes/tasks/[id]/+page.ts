import { apiClient } from "#lib/api/client.js";
import { loadFailure, unwrap, type LoadFailure } from "#lib/api/errors.js";
import { toTaskRun } from "#lib/api/mappers.js";
import { can } from "#lib/auth/permissions.js";
import { readRunQuery, runListParams } from "#lib/run-query.js";
import { readCursors } from "#lib/table-state.js";
import { fetchTaskDetail, type TaskDetail } from "#lib/task-detail.js";
import { manyAsked } from "#lib/task-copies.svelte.js";
import type { RunQuery } from "@runwisp/station-ui";
import type { PageLoad } from "./$types";

// The task and its first page of runs arrive together, before the page
// swaps in. The runs filter seeds from the URL, untracked: the page writes
// it (and ?tab=) back on every change, which mustn't reload the task.
export const load: PageLoad = async ({ params, parent, url, untrack }) => {
    const runsQuery = untrack(() => readRunQuery(url.searchParams));
    // The runs page on screen, so back from a run returns to it.
    const runsCursors = untrack(() => readCursors(url.searchParams));
    const empty = {
        runsCursors,
        detail: null as TaskDetail | null,
        loadError: null as LoadFailure | null,
        runsQuery,
        runsPage: null as RunsPage | null,
    };
    const { user } = await parent();
    const orgId = user?.activeOrgId;
    if (!orgId) return empty;

    // Several runners picked: the page lists their runs once it knows the
    // copies. Untracked, as picking runners on the page mustn't reload it.
    const many = untrack(() => manyAsked(url.searchParams.get("runners")));
    const runsPage = many
        ? Promise.resolve(null)
        : firstRuns(orgId, params.id, runsQuery, runsCursors.at(-1));
    try {
        const canReadRunners = can(user.permissions, "runners.read");
        const detail = await fetchTaskDetail(orgId, params.id, canReadRunners);
        return { ...empty, detail, runsPage: await runsPage };
    } catch (err) {
        return { ...empty, loadError: loadFailure(err, "This task couldn't be loaded.") };
    }
};

type RunsPage = NonNullable<Awaited<ReturnType<typeof firstRuns>>>;

function firstRuns(orgId: string, taskId: string, query: RunQuery, after?: string) {
    return (
        apiClient
            .GET("/api/v1/orgs/{orgId}/tasks/{taskId}/runs", {
                params: { path: { orgId, taskId }, query: runListParams(query, after) },
            })
            .then(unwrap)
            .then((res) => ({ ...res, runs: res.runs.map(toTaskRun) }))
            // The page reloads the list itself, and says why if that fails.
            .catch(() => null)
    );
}
