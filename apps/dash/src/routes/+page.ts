import { fetchOverview, type OverviewData } from "#lib/api/overview.js";
import { errorMessage } from "#lib/api/errors.js";
import { can } from "#lib/auth/permissions.js";
import type { PageLoad } from "./$types";

// The overview's first snapshot arrives before the page swaps in; the page
// refreshes it on its own from then on.
export const load: PageLoad = async ({ parent }) => {
    const empty = {
        overview: null as OverviewData | null,
        loadedAt: null as number | null,
        loadError: null as string | null,
    };
    const { user } = await parent();
    if (!user?.activeOrgId) return empty;
    try {
        const overview = await fetchOverview(user.activeOrgId, {
            tasks: can(user.permissions, "tasks.read"),
            runners: can(user.permissions, "runners.read"),
            checkIns: can(user.permissions, "checkins.read"),
        });
        return { ...empty, overview, loadedAt: Date.now() };
    } catch (err) {
        return { ...empty, loadError: errorMessage(err, "Failed to load the overview.") };
    }
};
