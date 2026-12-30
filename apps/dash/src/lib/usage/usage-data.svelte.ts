import { untrack } from "svelte";
import { apiClient } from "#lib/api/client.js";
import { errorMessage, unwrap } from "#lib/api/errors.js";
import { liveRefresh } from "#lib/live-refresh.js";
import type { Hours, Metric, Use } from "./usage.js";

/** The range and metric picked last. They follow the user from one Resources view to the next. */
export const usageView = $state<{ hours: Hours; metric: Metric }>({ hours: 720, metric: "cpu" });

export interface UsageFilter {
    orgId: string;
    runnerId?: string;
    taskIds?: string[];
}

/** Loads the answer to key() whenever it changes, and again each minute while it's about today. */
class Loaded<T> {
    value = $state.raw<T>();
    /** Why it failed; the last value stays. */
    error = $state<string>();
    #seq = 0;

    constructor(
        private readonly key: () => unknown,
        private readonly fetch: () => Promise<T>,
    ) {
        $effect(() => {
            JSON.stringify(this.key());
            untrack(() => void this.load());
            // Longer ranges move by less than a pixel a minute.
            if (usageView.hours <= 24) return liveRefresh(() => this.load(), 60_000);
        });
    }

    load = async () => {
        const seq = ++this.#seq;
        try {
            const value = await this.fetch();
            if (seq !== this.#seq) return;
            this.value = value;
            this.error = undefined;
        } catch (err) {
            if (seq === this.#seq) this.error = errorMessage(err, "Try again in a moment.");
        }
    };
}

export function loadUsage(filter: () => UsageFilter): Loaded<Use> {
    return new Loaded(
        () => [filter(), usageView.hours],
        async () => {
            const { orgId, runnerId, taskIds } = filter();
            const tz = Intl.DateTimeFormat().resolvedOptions().timeZone;
            return unwrap(
                await apiClient.GET("/api/v1/orgs/{orgId}/usage", {
                    params: {
                        path: { orgId },
                        query: { hours: usageView.hours, tz, runnerId, taskId: taskIds },
                    },
                }),
            );
        },
    );
}

export function loadRuns(filter: () => UsageFilter & { sort: Metric | "latest"; limit: number }) {
    return new Loaded(
        () => [filter(), usageView.hours],
        () => {
            const { orgId, runnerId, taskIds, sort, limit } = filter();
            return apiClient
                .GET("/api/v1/orgs/{orgId}/usage/runs", {
                    params: {
                        path: { orgId },
                        query: { hours: usageView.hours, runnerId, taskId: taskIds, sort, limit },
                    },
                })
                .then(unwrap);
        },
    );
}
