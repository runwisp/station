import { listInbox } from "#lib/api/notifications.js";
import type { PageLoad } from "./$types";

// The inbox's first page arrives before the page swaps in. A failed fetch
// leaves it to the inbox, which loads again and explains.
export const load: PageLoad = async ({ parent }) => {
    const { user } = await parent();
    const orgId = user?.activeOrgId;
    return { initial: orgId ? await listInbox(orgId).catch(() => null) : null };
};
