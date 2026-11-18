import { apiClient } from "#lib/api/client.js";
import { errorMessage, unwrap } from "#lib/api/errors.js";
import { loadInstanceOrgs, loadInstanceUsers } from "#lib/api/instance.js";
import type { PageLoad } from "./$types";

// The installation's overview and the first page of each list arrive
// before the page swaps in. A list that fails loads again in the page,
// which explains.
export const load: PageLoad = async ({ parent }) => {
    const empty = {
        instance: null as Awaited<ReturnType<typeof getInstance>> | null,
        orgs: null as Awaited<ReturnType<typeof loadInstanceOrgs>> | null,
        users: null as Awaited<ReturnType<typeof loadInstanceUsers>> | null,
        loadError: null as string | null,
    };
    const { user } = await parent();
    // Anyone else is sent to the forbidden page by the page itself.
    if (!user?.instance.operator) return empty;
    const orgs = loadInstanceOrgs("", undefined, 20).catch(() => null);
    const users = loadInstanceUsers("", undefined, 20).catch(() => null);
    try {
        return { ...empty, instance: await getInstance(), orgs: await orgs, users: await users };
    } catch (err) {
        return { ...empty, loadError: errorMessage(err, "The overview couldn't be loaded.") };
    }
};

async function getInstance() {
    return unwrap(await apiClient.GET("/api/v1/instance"));
}
