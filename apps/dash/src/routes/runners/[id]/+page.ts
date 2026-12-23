import { apiClient } from "#lib/api/client.js";
import { loadFailure, unwrap, type LoadFailure } from "#lib/api/errors.js";
import { toTaskRun } from "#lib/api/mappers.js";
import { canRunner, canSomeTasks } from "#lib/auth/permissions.js";
import { readRunQuery, runListParams } from "#lib/run-query.js";
import { readCursors } from "#lib/table-state.js";
import { fetchRunnerDetail, type RunnerDetail } from "#lib/runner-detail.js";
import type { RunQuery } from "@runwisp/station-ui";
import type { PageLoad } from "./$types";

// The runner and its first page of runs arrive together, before the page
// swaps in. The runs filter seeds from the URL, untracked: the page writes
// it (and ?tab=) back on every change, which mustn't reload the runner.
export const load: PageLoad = async ({ params, parent, url, untrack }) => {
    const runsQuery = untrack(() => readRunQuery(url.searchParams));
    // The runs page on screen, so back from a run returns to it.
    const runsCursors = untrack(() => readCursors(url.searchParams));
    const empty = {
        runsCursors,
        detail: null as RunnerDetail | null,
        loadError: null as LoadFailure | null,
        runsQuery,
        runsPage: null as RunsPage | null,
    };
    const { user } = await parent();
    const orgId = user?.activeOrgId;
    if (!orgId) return empty;

    const runsPage = firstRuns(orgId, params.id, runsQuery, runsCursors.at(-1));
    try {
        const detail = await fetchRunnerDetail(orgId, params.id, {
            canManageTokens: canRunner(user.permissions, "runners.manage.tokens", params.id),
            canReadTasks: canSomeTasks(user.permissions, "tasks.read"),
        });
        return { ...empty, detail, runsPage: await runsPage };
    } catch (err) {
        return { ...empty, loadError: loadFailure(err, "This runner couldn't be loaded.") };
    }
};

type RunsPage = NonNullable<Awaited<ReturnType<typeof firstRuns>>>;

function firstRuns(orgId: string, runnerId: string, query: RunQuery, after?: string) {
    return (
        apiClient
            .GET("/api/v1/orgs/{orgId}/runners/{runnerId}/runs", {
                params: { path: { orgId, runnerId }, query: runListParams(query, after) },
            })
            .then(unwrap)
            .then((res) => ({ ...res, runs: res.runs.map(toTaskRun) }))
            // The page reloads the list itself, and says why if that fails.
            .catch(() => null)
    );
}
