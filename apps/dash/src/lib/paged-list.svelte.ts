import { untrack } from "svelte";
import { CursorPages, type CursorPage } from "@runwisp/station-ui";
import { errorMessage, toastError } from "#lib/api/errors.js";

/**
 * A list screen's rows (tasks, runners, runs, members, roles, API tokens):
 * the page on screen, its cursor trail, and the loads that keep it current.
 * The host keeps its query and mirrors it and pages.trail to the URL; key
 * returns what besides the cursor decides the rows.
 */
export class PagedList<P extends CursorPage> {
    /** The response on screen, null until one lands. */
    page = $state<P | null>(null);
    loading = $state(true);
    /** A page has landed, so a later failure toasts instead of replacing the list. */
    loaded = $state(false);
    /** Why the list couldn't load, while none has. */
    error = $state<string | null>(null);
    readonly pages = new CursorPages();
    // Only the newest load lands: an older one finishing late (a live refresh
    // started before a delete or a filter change) can't roll the list back.
    #seq = 0;
    #inFlight = false;
    // The key of the rows on screen, so refetch skips what is already there.
    #shownKey = "";

    /**
     * fetchPage returns undefined while it can't ask (no org yet); failure
     * is the message a failed load shows ("Failed to load runners.").
     */
    constructor(
        private readonly fetchPage: (after: string | undefined) => Promise<P> | undefined,
        private readonly key: () => unknown,
        private readonly rows: (page: P) => unknown[],
        private readonly failure: string,
    ) {}

    #keyOf() {
        return JSON.stringify([this.key(), this.pages.after]);
    }

    /**
     * Takes in what the page's load brought (its page, or why it failed) and
     * the cursor trail it fetched for, before it renders.
     */
    adopt(page: P | null, error: string | null, cursors: string[]) {
        this.#seq++; // drop a load still in flight from before
        this.#inFlight = false;
        this.error = error;
        this.loaded = !!page;
        this.loading = false;
        this.pages.restore(cursors);
        this.page = page;
        if (page) this.pages.settle(page, this.rows(page).length);
        this.#shownKey = this.#keyOf();
    }

    /**
     * background: a quiet live refresh. It keeps the rows on screen, skips
     * while another load runs, and stays silent on failure.
     */
    async load(background = false) {
        if (background && this.#inFlight) return;
        const request = this.fetchPage(this.pages.after);
        if (!request) return;
        const seq = ++this.#seq;
        this.#inFlight = true;
        if (!background) this.loading = true;
        try {
            const page = await request;
            if (seq !== this.#seq) return;
            this.page = page;
            this.pages.settle(page, this.rows(page).length);
            this.loaded = true;
            this.error = null;
        } catch (err) {
            if (seq !== this.#seq) return;
            if (!this.loaded) this.error = errorMessage(err, this.failure);
            else if (!background) toastError(err, this.failure);
        } finally {
            if (seq === this.#seq) {
                this.loading = false;
                this.#inFlight = false;
            }
        }
    }

    /**
     * Loads the page on screen when its key or cursor changed. Call it from
     * an effect and return what it returns. ready: the host can load now.
     * debounceMs folds a burst of keystrokes in a search box into one request.
     */
    refetch(ready: boolean, debounceMs = 0): (() => void) | undefined {
        // Read first, so the calling effect subscribes to all of it.
        const key = this.#keyOf();
        if (!ready || key === this.#shownKey) return;
        const go = () => {
            this.#shownKey = key;
            untrack(() => void this.load());
        };
        if (!debounceMs) return void go();
        const t = setTimeout(go, debounceMs);
        return () => clearTimeout(t);
    }
}
