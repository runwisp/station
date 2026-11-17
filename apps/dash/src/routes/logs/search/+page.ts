import { redirect } from "@sveltejs/kit";
import { canSearchLogs, forbiddenHref } from "#lib/auth/permissions.js";
import type { PageLoad } from "./$types";

// The search reads logs, globally or for some tasks; without either there is
// nothing to search.
export const load: PageLoad = async ({ parent }) => {
    const { user } = await parent();
    if (user?.activeOrgId && !canSearchLogs(user.permissions)) {
        redirect(307, forbiddenHref("logs.read"));
    }
};
