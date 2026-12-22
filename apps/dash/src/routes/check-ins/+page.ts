import { savedPageSize } from "@runwisp/station-ui";
import { errorMessage } from "#lib/api/errors.js";
import { fetchCheckIns } from "#lib/checkins/api.js";
import type { CheckInList } from "#lib/checkins/checkins.js";
import { readCursors } from "#lib/table-state.js";
import type { PageLoad } from "./$types";

// The first page of check-ins arrives before the page swaps in. The filters
// seed from the URL, untracked: the page writes them back on every change,
// which mustn't rerun this load.
export const load: PageLoad = async ({ parent, url, untrack }) => {
    const { filter, cursors } = untrack(() => ({
        filter: {
            q: url.searchParams.get("q") ?? "",
            machine: url.searchParams.get("machine") ?? "",
            oldKey: url.searchParams.get("oldKey") ?? "",
        },
        cursors: readCursors(url.searchParams),
    }));
    const empty = {
        filter,
        cursors,
        list: null as CheckInList | null,
        loadError: null as string | null,
    };
    const { user } = await parent();
    if (!user?.activeOrgId) return empty;
    try {
        const list = await fetchCheckIns(user.activeOrgId, {
            q: filter.q || undefined,
            machine: filter.machine || undefined,
            oldKey: !!filter.oldKey || undefined,
            limit: savedPageSize(),
            after: cursors.at(-1),
        });
        return { ...empty, list };
    } catch (err) {
        return { ...empty, loadError: errorMessage(err, "Failed to load check-ins.") };
    }
};
