import { apiClient } from "#lib/api/client.js";
import { getAuthConfig } from "#lib/auth/session.js";
import type { PageLoad } from "./$types";

// Whether a changed email gets a verification link, and the orgs where the
// user is the last owner, which block deleting the account, and those where
// they are the only member, which go with it. A failed check
// leaves the button on; the delete itself still refuses. twoFactor is
// undefined when its status didn't load.
export const load: PageLoad = async () => {
    const [authConfig, twoFactor, blockers] = await Promise.all([
        getAuthConfig(),
        apiClient.GET("/api/v1/me/two-factor").catch(() => null),
        apiClient.GET("/api/v1/me/delete").catch(() => null),
    ]);
    return {
        authConfig,
        twoFactor: twoFactor?.data,
        deleteBlockers: blockers?.data?.orgs ?? [],
        deleteOrgs: blockers?.data?.deleted ?? [],
    };
};
