import { errorMessage } from "#lib/api/errors.js";
import { can } from "#lib/auth/permissions.js";
import { readCursors } from "#lib/table-state.js";
import type { LoadEvent } from "@sveltejs/kit";
import type { DashUser } from "../routes/+layout.js";

type ListLoadEvent = Pick<LoadEvent, "url" | "untrack"> & {
    parent: () => Promise<{ user: DashUser | null }>;
};

/**
 * Loads a list page's rows before the page swaps in, for the filter and page
 * in the URL (so back from a row returns to it). The URL is read untracked:
 * the page writes the filter back on every change, which mustn't rerun the
 * load. Without permission the page sends the user to /forbidden, so there is
 * nothing to fetch.
 */
export async function listLoad<Q, L>(
    { parent, url, untrack }: ListLoadEvent,
    readQuery: (sp: URLSearchParams) => Q,
    fetchList: (orgId: string, query: Q, after: string | undefined) => Promise<L>,
    failure: string,
    permission?: string,
) {
    const query = untrack(() => readQuery(url.searchParams));
    const cursors = untrack(() => readCursors(url.searchParams));
    const empty = { query, cursors, list: null as L | null, loadError: null as string | null };
    const { user } = await parent();
    if (!user?.activeOrgId || (permission && !can(user.permissions, permission))) return empty;
    try {
        return { ...empty, list: await fetchList(user.activeOrgId, query, cursors.at(-1)) };
    } catch (err) {
        return { ...empty, loadError: errorMessage(err, failure) };
    }
}
