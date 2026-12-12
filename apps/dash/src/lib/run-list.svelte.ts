import { CursorPages, type CursorPage, type RunQuery, type TaskRun } from "@runwisp/station-ui";
import { ApiError, toastError } from "#lib/api/errors.js";
import { toTaskRun } from "#lib/api/mappers.js";
import { runListParams, sameRunQuery } from "#lib/run-query.js";

type RunPage = CursorPage & { runs: Parameters<typeof toTaskRun>[0][] };

/**
 * The Runs tab of a task or runner page: the rows on screen, their query
 * and cursor. The host adopts each load, then calls refetch from an effect
 * so a filter, sort or page change reloads the list.
 */
export class RunList {
    runs = $state<TaskRun[]>([]);
    loading = $state(false);
    query = $state() as RunQuery;
    readonly pages = new CursorPages();
    // Bumped per request (and per load adopted); only the newest lands, so
    // a slow live refresh can't undo a filter change.
    #seq = 0;
    // The key of the rows on screen, so refetch skips what the load brought.
    #shownKey = "";

    /**
     * fetchPage returns undefined while it can't ask (no org yet). scope is
     * whatever else decides the list (the task, the runner, the runners
     * picked); it is part of the refetch key.
     */
    constructor(
        query: () => RunQuery,
        private readonly fetchPage: (
            params: ReturnType<typeof runListParams>,
        ) => Promise<RunPage> | undefined,
        private readonly scope: () => unknown,
    ) {
        this.query = query();
    }

    #keyOf(scope: unknown) {
        return JSON.stringify([scope, this.query, this.pages.after]);
    }

    /**
     * Takes in a page load's runs (page null: the load couldn't fetch them,
     * so refetch fetches and explains it again). loadedScope is the scope
     * the load fetched for.
     */
    adopt(
        query: RunQuery,
        cursors: string[],
        page: (CursorPage & { runs: TaskRun[] }) | null,
        loadedScope: unknown = this.scope(),
    ) {
        this.query = query;
        this.pages.restore(cursors);
        this.#seq++; // drop the previous page's runs still in flight
        this.runs = page?.runs ?? [];
        if (page) this.pages.settle(page);
        this.#shownKey = page ? this.#keyOf(loadedScope) : "";
    }

    /** Loads the list when its query, page or scope changed (ready: the host can show it). */
    refetch(ready: boolean) {
        // Read first, so the calling effect subscribes to all of it.
        const key = this.#keyOf(this.scope());
        if (!ready || key === this.#shownKey) return;
        this.#shownKey = key;
        void this.load();
    }

    /**
     * background: a quiet refetch (live refresh) that keeps the rows and
     * stays silent on failure.
     */
    async load(background = false) {
        const request = this.fetchPage(runListParams(this.query, this.pages.after));
        if (!request) return;
        const seq = ++this.#seq;
        if (!background) this.loading = true;
        try {
            const res = await request;
            if (seq !== this.#seq) return;
            this.runs = res.runs.map(toTaskRun);
            this.pages.settle(res);
        } catch (err) {
            // A missing task or runner already gets the page-level error state.
            if (
                !background &&
                seq === this.#seq &&
                !(err instanceof ApiError && err.status === 404)
            ) {
                toastError(err, "Failed to load runs.");
            }
        } finally {
            if (seq === this.#seq) this.loading = false;
        }
    }

    setQuery(query: RunQuery) {
        if (sameRunQuery(query, this.query)) return;
        this.query = query;
        this.pages.reset();
    }
}
