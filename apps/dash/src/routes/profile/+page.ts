import { apiClient } from "#lib/api/client.js";
import { getAuthConfig } from "#lib/auth/session.js";
import type { PageLoad } from "./$types";

// Whether a changed email gets a verification link, and the orgs where the
// user is the last owner, which block deleting the account, and those where
// they are the only member, which go with it. A failed check
// leaves the button on; the delete itself still refuses.
export const load: PageLoad = async () => {
    const [authConfig, blockers] = await Promise.all([
        getAuthConfig(),
        apiClient.GET("/api/v1/me/delete").catch(() => null),
    ]);
    return {
        authConfig,
        deleteBlockers: blockers?.data?.orgs ?? [],
        deleteOrgs: blockers?.data?.deleted ?? [],
    };
};
