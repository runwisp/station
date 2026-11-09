import { apiClient } from "./client";
import { unwrap } from "./errors";

// The operator's lists on the Station page: one keyset page of orgs (by
// name) or users (by sign-up time), as PagedList takes it.

export async function loadInstanceOrgs(q: string, after: string | undefined, limit: number) {
    const res = unwrap(
        await apiClient.GET("/api/v1/instance/orgs", {
            params: { query: { q: q || undefined, after, limit } },
        }),
    );
    return { ...res, rows: res.orgs };
}

export async function loadInstanceUsers(q: string, after: string | undefined, limit: number) {
    const res = unwrap(
        await apiClient.GET("/api/v1/instance/users", {
            params: { query: { q: q || undefined, after, limit } },
        }),
    );
    return { ...res, rows: res.users };
}
