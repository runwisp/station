import { redirect } from "@sveltejs/kit";
import { apiClient } from "#lib/api/client.js";
import { errorMessage, unwrap } from "#lib/api/errors.js";
import { toMemberRole } from "#lib/api/mappers.js";
import { can, forbiddenHref } from "#lib/auth/permissions.js";
import type { MemberRole } from "@runwisp/station-ui";
import type { PageLoad } from "./$types";

// The roles to pick from arrive before the page swaps in.
export const load: PageLoad = async ({ parent }) => {
    const empty = { availableRoles: [] as MemberRole[], rolesError: null as string | null };
    const { user } = await parent();
    const orgId = user?.activeOrgId;
    if (!orgId) return empty;
    if (!can(user.permissions, "members.manage.invite"))
        redirect(307, forbiddenHref("members.manage.invite"));
    try {
        const res = await apiClient.GET("/api/v1/orgs/{orgId}/roles", {
            // An org has at most 100 roles, so one page of 200 holds them all.
            params: { path: { orgId }, query: { limit: 200 } },
        });
        return { ...empty, availableRoles: (unwrap(res).roles ?? []).map(toMemberRole) };
    } catch (err) {
        // The form still works without them; the page says why they're missing.
        return { ...empty, rolesError: errorMessage(err, "Failed to load roles.") };
    }
};
