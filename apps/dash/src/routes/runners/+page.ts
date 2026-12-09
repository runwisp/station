import { errorMessage } from "#lib/api/errors.js";
import { LIST_DEFAULTS, fetchRunnerList } from "#lib/list-pages.js";
import { readCursors, readTableQuery } from "#lib/table-state.js";
import type { PageLoad } from "./$types";

// The first page of runners arrives before the page swaps in. The filter
// seeds from the URL, untracked: the page writes it back on every change,
// which mustn't rerun this load.
export const load: PageLoad = async ({ parent, url, untrack }) => {
    const query = untrack(() => readTableQuery(LIST_DEFAULTS, url.searchParams));
    // The page on screen, so back from a runner returns to it.
    const cursors = untrack(() => readCursors(url.searchParams));
    const empty = {
        query,
        cursors,
        list: null as Awaited<ReturnType<typeof fetchRunnerList>> | null,
        loadError: null as string | null,
    };
    const { user } = await parent();
    if (!user?.activeOrgId) return empty;
    try {
        return { ...empty, list: await fetchRunnerList(user.activeOrgId, query, cursors.at(-1)) };
    } catch (err) {
        return { ...empty, loadError: errorMessage(err, "Failed to load runners.") };
    }
};
