import { redirect } from "@sveltejs/kit";
import { can, forbiddenHref } from "#lib/auth/permissions.js";
import type { PageLoad } from "./$types";

export const load: PageLoad = async ({ parent }) => {
    const { user } = await parent();
    if (user?.activeOrgId && !can(user.permissions, "checkins.manage.edit"))
        redirect(307, forbiddenHref("checkins.manage.edit"));
};
