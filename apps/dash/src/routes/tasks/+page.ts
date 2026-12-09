import { errorMessage } from "#lib/api/errors.js";
import { LIST_DEFAULTS, fetchTaskList } from "#lib/list-pages.js";
import { readCursors, readTableQuery } from "#lib/table-state.js";
import type { PageLoad } from "./$types";

// The first page of tasks arrives before the page swaps in. The filter seeds
// from the URL, untracked: the page writes it back on every change, which
// mustn't rerun this load.
export const load: PageLoad = async ({ parent, url, untrack }) => {
    const query = untrack(() => readTableQuery(LIST_DEFAULTS, url.searchParams));
    // The page and trash view on screen, so back from a task returns to them.
    const cursors = untrack(() => readCursors(url.searchParams));
    const showRemoved = untrack(() => url.searchParams.get("removed") === "1");
    const empty = {
        query,
        cursors,
        showRemoved,
        list: null as Awaited<ReturnType<typeof fetchTaskList>> | null,
        loadError: null as string | null,
    };
    const { user } = await parent();
    if (!user?.activeOrgId) return empty;
    try {
        return {
            ...empty,
            list: await fetchTaskList(user.activeOrgId, query, cursors.at(-1), showRemoved),
        };
    } catch (err) {
        return { ...empty, loadError: errorMessage(err, "Failed to load tasks.") };
    }
};
