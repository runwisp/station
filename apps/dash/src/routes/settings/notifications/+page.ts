import { listNotifiers, listRoutes } from "#lib/api/notifications.js";
import type { PageLoad } from "./$types";

// The open tab's first page arrives before the page swaps in. The tab is
// read untracked: switching tabs rewrites ?tab=, which mustn't reload; a tab
// opened later loads its own data. A failed fetch leaves it to the tab,
// which loads again and explains.
export const load: PageLoad = async ({ parent, url, untrack }) => {
    const tab = untrack(() => url.searchParams.get("tab"));
    const initial = {
        channels: null as Awaited<ReturnType<typeof listNotifiers>> | null,
        routing: null as {
            routes: Awaited<ReturnType<typeof listRoutes>>;
            notifiers: Awaited<ReturnType<typeof listNotifiers>>;
        } | null,
    };
    const { user } = await parent();
    const orgId = user?.activeOrgId;
    if (!orgId) return { initial };
    // The same first pages the tabs ask for.
    if (tab !== "channels")
        initial.routing = await Promise.all([
            listRoutes(orgId, { limit: 20 }),
            listNotifiers(orgId, { limit: 200 }),
        ])
            .then(([routes, notifiers]) => ({ routes, notifiers }))
            .catch(() => null);
    else initial.channels = await listNotifiers(orgId, { limit: 20 }).catch(() => null);
    return { initial };
};
