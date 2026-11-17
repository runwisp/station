import { errorMessage } from "#lib/api/errors.js";
import { can } from "#lib/auth/permissions.js";
import { LIST_DEFAULTS, fetchRoleList } from "#lib/list-pages.js";
import { readTableQuery } from "#lib/table-state.js";
import type { PageLoad } from "./$types";

// The first page of roles arrives before the page swaps in. The filter
// seeds from the URL, untracked: the page writes it back on every change,
// which mustn't rerun this load. Without org.manage.roles the page sends the
// user to /forbidden, so there is nothing to fetch.
export const load: PageLoad = async ({ parent, url, untrack }) => {
    const query = untrack(() => readTableQuery(LIST_DEFAULTS, url.searchParams));
    const empty = {
        query,
        list: null as Awaited<ReturnType<typeof fetchRoleList>> | null,
        loadError: null as string | null,
    };
    const { user } = await parent();
    if (!user?.activeOrgId || !can(user.permissions, "org.manage.roles")) return empty;
    try {
        return { ...empty, list: await fetchRoleList(user.activeOrgId, query, undefined) };
    } catch (err) {
        return { ...empty, loadError: errorMessage(err, "Failed to load roles.") };
    }
};
