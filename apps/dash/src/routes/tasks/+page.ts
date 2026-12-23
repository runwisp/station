import { fetchTaskList } from "#lib/list-pages.js";
import { listLoad } from "#lib/list-load.js";
import { readTableQuery } from "#lib/table-state.js";
import type { PageLoad } from "./$types";

export const load: PageLoad = async (event) => {
    // The trash view, untracked like the query: the page writes it too.
    const showRemoved = event.untrack(() => event.url.searchParams.get("removed") === "1");
    const list = await listLoad(
        event,
        readTableQuery,
        (orgId, query, after) => fetchTaskList(orgId, query, after, showRemoved),
        "Failed to load tasks.",
    );
    return { ...list, showRemoved };
};
