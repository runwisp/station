import { redirect } from "@sveltejs/kit";
import { loadFailure, type LoadFailure } from "#lib/api/errors.js";
import { can, forbiddenHref } from "#lib/auth/permissions.js";
import { fetchRoleDetail, type RoleDetail } from "#lib/role-detail.js";
import type { PageLoad } from "./$types";

// The role arrives before the page swaps in.
export const load: PageLoad = async ({ params, parent }) => {
    const empty = { detail: null as RoleDetail | null, loadError: null as LoadFailure | null };
    const { user } = await parent();
    const orgId = user?.activeOrgId;
    if (!orgId) return empty;
    if (!can(user.permissions, "org.manage.roles"))
        redirect(307, forbiddenHref("org.manage.roles"));
    try {
        return { ...empty, detail: await fetchRoleDetail(orgId, params.id) };
    } catch (err) {
        return { ...empty, loadError: loadFailure(err, "This role couldn't be loaded.") };
    }
};
