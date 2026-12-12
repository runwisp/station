import { errorMessage } from "#lib/api/errors.js";
import { can } from "#lib/auth/permissions.js";
import { LIST_DEFAULTS, fetchMemberList } from "#lib/list-pages.js";
import { readCursors, readTableQuery } from "#lib/table-state.js";
import type { PageLoad } from "./$types";

// The first page of members arrives before the page swaps in. The filter
// seeds from the URL, untracked: the page writes it back on every change,
// which mustn't rerun this load. Without members.read the page sends the
// user to /forbidden, so there is nothing to fetch.
export const load: PageLoad = async ({ parent, url, untrack }) => {
    const query = untrack(() => readTableQuery(LIST_DEFAULTS, url.searchParams));
    // The page on screen, so back from a row returns to it.
    const cursors = untrack(() => readCursors(url.searchParams));
    const empty = {
        query,
        cursors,
        list: null as Awaited<ReturnType<typeof fetchMemberList>> | null,
        loadError: null as string | null,
    };
    const { user } = await parent();
    if (!user?.activeOrgId || !can(user.permissions, "members.read")) return empty;
    try {
        return { ...empty, list: await fetchMemberList(user.activeOrgId, query, cursors.at(-1)) };
    } catch (err) {
        return { ...empty, loadError: errorMessage(err, "Failed to load members.") };
    }
};
