import { goto } from "$app/navigation";
import { toast } from "@runwisp/ui/utils/toast.svelte.js";
import createClient from "openapi-fetch";
import { hadSession, storeSignedIn } from "#lib/auth/session.js";
import { NetworkError, unwrap } from "./errors";
import type { paths } from "./schema";

// The dashboard is served by the station it talks to, so API paths stay relative.
export const apiClient = createClient<paths>({ credentials: "include" });

// handleAuthRedirect centralizes what to do on an auth failure so paths that
// bypass the openapi-fetch client (raw fetch / SSE archive download in
// log-streaming.ts) can reuse the exact same behavior the interceptor applies:
//   401 → bounce to /login (the session is gone)
//   403 → toast and, for navigations/GETs, route to the friendly /forbidden
// `method` mirrors a Request method; non-GET callers (mutations, downloads)
// pass "GET" when the failure should still take over the whole view.
// Returns true if it acted, so callers can skip their own error handling.
export function handleAuthRedirect(status: number, method = "GET"): boolean {
    if (status === 401) {
        if (window.location.pathname === "/login") return true;
        const next = encodeURIComponent(window.location.pathname + window.location.search);
        // A session this browser held just ended: say so on the sign-in page,
        // as the root layout does on first load. (session.ts imports this
        // module too; the cycle is safe because both only call each other
        // inside functions.)
        const reason = hadSession() ? "reason=session-ended&" : "";
        storeSignedIn(false);
        goto(`/login?${reason}next=${next}`, { replace: true });
        return true;
    }
    if (status === 403) {
        if (window.location.pathname === "/forbidden") return true;
        toast.warning("You don't have permission to do that.");
        if (method === "GET") goto("/forbidden", { replace: true });
        return true;
    }
    return false;
}

// Surface failures globally instead of leaving the user staring at a silent
// page (route-level catches only console.error):
//   - 401: the session is gone; bounce to /login.
//   - 403: stale-session permission revocations toast and (for GETs) redirect
//     to the friendly /forbidden page.
//   - 5xx: generic server-error toast.
//   - network errors (fetch rejected: api unreachable): connectivity toast.
// The toast store dedupes identical type+message pairs, so a page firing
// several parallel loads produces a single toast.
apiClient.use({
    onResponse({ response, request }) {
        // Auth pages (sign-in, sign-up, reset) render every failure inline.
        const path = new URL(request.url).pathname;
        if (path.startsWith("/api/v1/auth/")) return;

        if (response.status >= 500) {
            toast.error("The server returned an error. Please try again.");
            return;
        }
        if (response.status !== 401 && response.status !== 403) return;
        // GET /me is the layout's "is anyone signed in?" probe (getMe): a 401
        // there means a signed-out visitor, which public pages render.
        if (response.status === 401 && path === "/api/v1/me" && request.method === "GET") return;
        // A session that dies mid-page (expired, revoked, evicted) would
        // otherwise leave the page frozen on stale data.
        handleAuthRedirect(response.status, request.method);
    },
    onError({ error }) {
        // Callers catch a NetworkError and skip their own toast (alreadyReported).
        toast.error("Cannot reach the server. Check your connection.");
        return new NetworkError(error);
    },
});

// dispatchTask fires an immediate Run-Now for a task and returns the id of
// the run it created. Navigation is the caller's concern. Shared by the
// task list, task detail, and run-detail (rerun) views; a rerun passes the
// run's input values so it runs the same way.
export async function dispatchTask(
    orgId: string,
    runnerId: string,
    taskId: string,
    inputValues?: Record<string, string> | null,
): Promise<string> {
    const res = unwrap(
        await apiClient.POST("/api/v1/orgs/{orgId}/runners/{runnerId}/tasks/{taskId}/dispatch", {
            params: { path: { orgId, runnerId, taskId } },
            body: inputValues ? { inputValues } : {},
        }),
    );
    return res.runId;
}

