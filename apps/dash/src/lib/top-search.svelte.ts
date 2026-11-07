import { apiClient } from "#lib/api/client.js";
import { can, canSomeTasks } from "#lib/auth/permissions.js";
import type { TopSearchItem } from "@runwisp/station-ui";

export type SearchScope = { kind: "task" | "runner"; id: string; label: string };

// The task or runner whose pages these are, which the top bar search starts
// scoped to. A task is labelled with the name the page put in its trail: a
// link on a run's page, the last item on the task's own.
export function searchScopeFor(
    pathname: string,
    trail: { label: string; href?: string }[],
): SearchScope | null {
    const m = /^\/(tasks|runners)\/([^/]+)/.exec(pathname);
    if (!m || m[2] === "new" || m[2] === "connect") return null;
    const id = decodeURIComponent(m[2]);
    if (m[1] === "runners") return { kind: "runner", id, label: id };
    const base = `/tasks/${m[2]}`;
    const label =
        trail.find((i) => i.href === base)?.label ??
        (pathname === base ? trail.at(-1)?.label : undefined) ??
        id;
    return { kind: "task", id, label };
}

// Tasks and runners matching the top bar's query, five of each, fetched after
// a short pause in typing. A late answer to an older query is dropped.
export class TopSearchResults {
    tasks = $state<TopSearchItem[]>([]);
    runners = $state<TopSearchItem[]>([]);
    #seq = 0;
    #timer: ReturnType<typeof setTimeout> | undefined;

    query(q: string, orgId: string | undefined, perms: string[]) {
        clearTimeout(this.#timer);
        const seq = ++this.#seq;
        if (!q || !orgId) {
            this.tasks = [];
            this.runners = [];
            return;
        }
        this.#timer = setTimeout(async () => {
            const path = { orgId };
            const [t, r] = await Promise.all([
                canSomeTasks(perms, "tasks.read")
                    ? apiClient.GET("/api/v1/orgs/{orgId}/tasks", {
                          params: { path, query: { q, sort: "name", limit: 5 } },
                      })
                    : null,
                can(perms, "runners.read")
                    ? apiClient.GET("/api/v1/orgs/{orgId}/runners", {
                          params: { path, query: { q, limit: 5 } },
                      })
                    : null,
            ]);
            if (seq !== this.#seq) return;
            this.tasks = (t?.data?.tasks ?? []).map((x) => ({
                label: x.displayName,
                sub: x.runnerId,
                href: `/tasks/${encodeURIComponent(x.id)}`,
            }));
            this.runners = (r?.data?.runners ?? []).map((x) => ({
                label: x.id,
                href: `/runners/${encodeURIComponent(x.id)}`,
            }));
        }, 150);
    }
}
