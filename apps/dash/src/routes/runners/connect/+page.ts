import { redirect } from "@sveltejs/kit";
import { forbiddenHref, missingToConnectRunner } from "#lib/auth/permissions.js";
import type { PageLoad } from "./$types";

// Turned away before the page renders, not after.
export const load: PageLoad = async ({ parent }) => {
    const { user } = await parent();
    const missing = user?.activeOrgId ? missingToConnectRunner(user.permissions) : null;
    if (missing) redirect(307, forbiddenHref(missing));
};
