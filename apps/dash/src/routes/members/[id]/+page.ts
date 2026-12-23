import { redirect } from "@sveltejs/kit";
import { loadFailure, type LoadFailure } from "#lib/api/errors.js";
import { can, forbiddenHref } from "#lib/auth/permissions.js";
import { fetchMemberDetail, type MemberDetail } from "#lib/member-detail.js";
import type { PageLoad } from "./$types";

// The member and the roles to pick from arrive before the page swaps in.
export const load: PageLoad = async ({ params, parent }) => {
    const empty = { detail: null as MemberDetail | null, loadError: null as LoadFailure | null };
    const { user } = await parent();
    const orgId = user?.activeOrgId;
    if (!orgId) return empty;
    // Readers get the page read-only: MemberDetailPage locks the form
    // without members.manage.edit.
    if (!can(user.permissions, "members.read")) redirect(307, forbiddenHref("members.read"));

    let detail: MemberDetail;
    try {
        detail = await fetchMemberDetail(orgId, params.id);
    } catch (err) {
        return { ...empty, loadError: loadFailure(err, "This member couldn't be loaded.") };
    }
    // Your own membership isn't editable; your profile is.
    if (detail.userId === user.id) redirect(307, "/profile");
    return { ...empty, detail };
};
