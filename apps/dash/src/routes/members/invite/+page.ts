import { redirect } from "@sveltejs/kit";
import { can, forbiddenHref } from "#lib/auth/permissions.js";
import { fetchAllRoles } from "#lib/list-pages.js";
import type { MemberRole } from "@runwisp/station-ui";
import type { PageLoad } from "./$types";

// The roles to pick from arrive before the page swaps in.
export const load: PageLoad = async ({ parent }) => {
    const empty = { availableRoles: [] as MemberRole[], rolesError: null as unknown };
    const { user } = await parent();
    const orgId = user?.activeOrgId;
    if (!orgId) return empty;
    if (!can(user.permissions, "members.manage.invite"))
        redirect(307, forbiddenHref("members.manage.invite"));
    try {
        return { ...empty, availableRoles: await fetchAllRoles(orgId) };
    } catch (err) {
        // The form still works without them; the page says why they're missing.
        return { ...empty, rolesError: err };
    }
};
