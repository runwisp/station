import { errorMessage } from "#lib/api/errors.js";
import { fetchRunList } from "#lib/list-pages.js";
import { readRunQuery } from "#lib/run-query.js";
import { readCursors } from "#lib/table-state.js";
import type { PageLoad } from "./$types";

// The first page of runs arrives before the page swaps in. The filter seeds
// from the URL, untracked: the page writes it back on every change, which
// mustn't rerun this load.
export const load: PageLoad = async ({ parent, url, untrack }) => {
    const query = untrack(() => readRunQuery(url.searchParams));
    // The page on screen, so back from a run returns to it.
    const cursors = untrack(() => readCursors(url.searchParams));
    const empty = {
        query,
        cursors,
        list: null as Awaited<ReturnType<typeof fetchRunList>> | null,
        loadError: null as string | null,
    };
    const { user } = await parent();
    if (!user?.activeOrgId) return empty;
    try {
        return { ...empty, list: await fetchRunList(user.activeOrgId, query, cursors.at(-1)) };
    } catch (err) {
        return { ...empty, loadError: errorMessage(err, "Failed to load runs.") };
    }
};
