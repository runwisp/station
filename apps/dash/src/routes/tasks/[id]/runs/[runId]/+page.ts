import { apiClient } from "#lib/api/client.js";
import { ApiError, errorMessage } from "#lib/api/errors.js";
import {
    fetchRunDetail,
    loadRunNeighbours,
    toRunTaskInfo,
    type RunDetail,
    type RunNeighbours,
    type RunTaskInfo,
} from "#lib/run-detail.js";
import type { PageLoad } from "./$types";

// The run, its task and the runs around it arrive together, before the
// page swaps in, so it lands whole instead of filling in piece by piece.
export const load: PageLoad = async ({ params, parent, url, untrack }) => {
    const empty = {
        detail: null as RunDetail | null,
        taskName: "",
        taskInfo: null as RunTaskInfo | null,
        neighbours: null as RunNeighbours | null,
        loadError: null as string | null,
    };
    const { user } = await parent();
    const orgId = user?.activeOrgId;
    // A notification's link for another org (?org=): the layout switches
    // orgs and reloads, so don't sit out the 404 grace on the wrong one.
    // Untracked: the layout drops ?org= once it matches, which mustn't load
    // the run again; an org switch reruns this through parent().
    const linkOrg = untrack(() => url.searchParams.get("org"));
    if (!orgId || (linkOrg && linkOrg !== orgId)) return empty;
    const { id: taskId, runId } = params;

    const task = apiClient
        .GET("/api/v1/orgs/{orgId}/tasks/{taskId}", { params: { path: { orgId, taskId } } })
        .then((res) => res.data?.task.task ?? null)
        .catch(() => null);
    const around = () => loadRunNeighbours(orgId, taskId, { id: runId }).catch(() => null);
    const neighbours = around();

    let found: Awaited<ReturnType<typeof fetchWithGrace>>;
    try {
        found = await fetchWithGrace(orgId, taskId, runId);
    } catch (err) {
        return {
            ...empty,
            loadError:
                err instanceof ApiError && err.status === 404
                    ? "This run doesn't exist. It may have been deleted."
                    : errorMessage(err, "This run couldn't be loaded."),
        };
    }

    const t = await task;
    return {
        ...empty,
        detail: found.detail,
        taskName: t?.displayName ?? found.detail.run.taskId ?? "",
        taskInfo: t ? toRunTaskInfo(t) : null,
        // The first window was asked for around a run not inserted yet.
        neighbours: await (found.retried ? around() : neighbours),
    };
};

// 404 grace: after Run now or Rerun the dashboard lands here before the
// scheduler's async insert does (~100–300ms), so retry briefly.
async function fetchWithGrace(orgId: string, taskId: string, runId: string) {
    for (let attempt = 0; ; attempt++) {
        try {
            return { detail: await fetchRunDetail(orgId, taskId, runId), retried: attempt > 0 };
        } catch (err) {
            if (!(err instanceof ApiError && err.status === 404) || attempt >= 12) throw err;
            await new Promise((r) => setTimeout(r, 250));
        }
    }
}
