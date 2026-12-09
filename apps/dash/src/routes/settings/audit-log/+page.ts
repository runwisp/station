import { apiClient } from "#lib/api/client.js";
import type { components } from "#lib/api/schema.js";
import { errorMessage, unwrap } from "#lib/api/errors.js";
import { can } from "#lib/auth/permissions.js";
import type { PageLoad } from "./$types";

// The first page of events arrives before the page swaps in, narrowed to
// one target or one user when the URL says so (a "View all" link).
export const load: PageLoad = async ({ parent, url }) => {
    // targetId repeats for one task's copies on several runners.
    const targetIds = url.searchParams.getAll("targetId");
    const filter = {
        targetId: targetIds.length ? targetIds : undefined,
        actor: url.searchParams.get("actor") || undefined,
    };
    const empty = {
        filter,
        events: null as components["schemas"]["AuditEventDTO"][] | null,
        nextCursor: "",
        loadError: null as string | null,
        unlicensed: false,
    };
    const { user } = await parent();
    const orgId = user?.activeOrgId;
    // Without org.manage.audit the page sends the user to the forbidden page.
    if (!orgId || !can(user.permissions, "org.manage.audit")) return empty;
    // The audit log is a licensed feature: without it nothing is recorded and
    // the read is refused.
    if (!user.instance.grants.includes("audit_log")) return { ...empty, unlicensed: true };
    try {
        const res = unwrap(
            await apiClient.GET("/api/v1/orgs/{orgId}/audit-events", {
                params: { path: { orgId }, query: { limit: 50, ...filter } },
            }),
        );
        return { ...empty, events: res.events ?? [], nextCursor: res.nextCursor ?? "" };
    } catch (err) {
        return { ...empty, loadError: errorMessage(err, "The audit log couldn't be loaded.") };
    }
};
