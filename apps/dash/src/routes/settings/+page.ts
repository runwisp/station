import { apiClient } from "#lib/api/client.js";
import { unwrap } from "#lib/api/errors.js";
import { can } from "#lib/auth/permissions.js";
import type { PageLoad } from "./$types";

// The org's settings arrive before the page swaps in, so the fields open
// filled instead of changing under the cursor.
export const load: PageLoad = async ({ parent }) => {
    const { user } = await parent();
    const orgId = user?.activeOrgId;
    // A setting that failed to load; the page says so with a toast.
    const failures: { err: unknown; message: string }[] = [];
    const settled = <T>(p: Promise<T>, message: string) =>
        p.catch((err: unknown) => {
            failures.push({ err, message });
            return null;
        });
    if (!orgId) return { lastOwner: false, logStorage: null, retention: null, failures };
    const path = { orgId };
    const canManage = can(user.permissions, "org.manage.settings");
    const [lastOwner, logStorage, retention] = await Promise.all([
        // The org's only owner can't leave; their own membership says so.
        user.permissions.includes("*")
            ? apiClient
                  .GET("/api/v1/orgs/{orgId}/members/me", { params: { path } })
                  .then((res) => unwrap(res).member.lastOwner)
                  .catch(() => false)
            : false,
        canManage
            ? settled(
                  apiClient
                      .GET("/api/v1/orgs/{orgId}/settings/log-storage", { params: { path } })
                      .then(unwrap),
                  "Couldn't load the log storage setting.",
              )
            : null,
        canManage
            ? settled(
                  apiClient
                      .GET("/api/v1/orgs/{orgId}/settings/retention", { params: { path } })
                      .then(unwrap),
                  "Couldn't load the retention settings.",
              )
            : null,
    ]);
    return { lastOwner, logStorage, retention, failures };
};
