import { redirect } from "@sveltejs/kit";
import { can, forbiddenHref } from "#lib/auth/permissions.js";
import type { PageLoad } from "./$types";

// Turned away before the page renders, not after.
export const load: PageLoad = async ({ parent }) => {
    const { user } = await parent();
    if (user?.activeOrgId && !can(user.permissions, "org.manage.roles"))
        redirect(307, forbiddenHref("org.manage.roles"));
};
