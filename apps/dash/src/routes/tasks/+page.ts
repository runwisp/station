import { errorMessage } from "#lib/api/errors.js";
import { LIST_DEFAULTS, fetchTaskList } from "#lib/list-pages.js";
import { readTableQuery } from "#lib/table-state.js";
import type { PageLoad } from "./$types";

// The first page of tasks arrives before the page swaps in. The filter seeds
// from the URL, untracked: the page writes it back on every change, which
// mustn't rerun this load.
export const load: PageLoad = async ({ parent, url, untrack }) => {
    const query = untrack(() => readTableQuery(LIST_DEFAULTS, url.searchParams));
    const empty = {
        query,
        list: null as Awaited<ReturnType<typeof fetchTaskList>> | null,
        loadError: null as string | null,
    };
    const { user } = await parent();
    if (!user?.activeOrgId) return empty;
    try {
        return { ...empty, list: await fetchTaskList(user.activeOrgId, query, undefined, false) };
    } catch (err) {
        return { ...empty, loadError: errorMessage(err, "Failed to load tasks.") };
    }
};
