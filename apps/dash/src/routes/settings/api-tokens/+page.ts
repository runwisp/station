import { errorMessage } from "#lib/api/errors.js";
import { can } from "#lib/auth/permissions.js";
import { LIST_DEFAULTS, fetchApiTokens, fetchCurlTasks } from "#lib/list-pages.js";
import type { PageLoad } from "./$types";

// The first page of tokens and the curl example's tasks arrive before the
// page swaps in. Without org.manage.tokens the page sends the user to /forbidden,
// so there is nothing to fetch.
export const load: PageLoad = async ({ parent }) => {
    const empty = {
        list: null as Awaited<ReturnType<typeof fetchApiTokens>> | null,
        tasks: [] as Awaited<ReturnType<typeof fetchCurlTasks>>,
        loadError: null as string | null,
    };
    const { user } = await parent();
    const orgId = user?.activeOrgId;
    if (!orgId || !can(user.permissions, "org.manage.tokens")) return empty;
    const tasks = fetchCurlTasks(orgId);
    try {
        const list = await fetchApiTokens(orgId, LIST_DEFAULTS.pageSize, undefined);
        return { ...empty, list, tasks: await tasks };
    } catch (err) {
        return { ...empty, loadError: errorMessage(err, "Failed to load API tokens.") };
    }
};
