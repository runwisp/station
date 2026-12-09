import { savedPageSize } from "./page-size.js";

/** The paging half of a list response, as every Station list returns it. */
export interface CursorPage {
    nextCursor?: string;
    total?: number;
    totalCapped?: boolean;
}

/**
 * Where a host stands in a keyset-paged list. The station pages by cursor,
 * never by offset, so the way back is the stack of cursors walked so far.
 * The host reloads whenever `after` changes, and calls `reset` when the
 * filters or the sort change.
 */
export class CursorPages {
    /** Cursor of the page on screen; undefined for the first page. */
    after = $state<string | undefined>(undefined);
    /** Cursor of the next page; undefined on the last page. */
    next = $state<string | undefined>(undefined);
    /** Matching rows, from the first page; capped means "at least". */
    total = $state<number | undefined>(undefined);
    capped = $state(false);
    /** Rows per page, for a host that keeps it here rather than its own. */
    pageSize = $state(savedPageSize());
    #back = $state<(string | undefined)[]>([]);

    /** Zero-based number of the page on screen. */
    get index(): number {
        return this.#back.length;
    }

    /**
     * Cursors of the pages walked past the first, oldest first; the last is
     * the page on screen. A host keeps it in the URL to come back to.
     */
    get trail(): string[] {
        return this.index === 0 ? [] : ([...this.#back.slice(1), this.after] as string[]);
    }

    /** Stands on the page a trail leads to, with Prev walking it back. */
    restore(trail: string[]): void {
        this.reset();
        if (trail.length === 0) return;
        this.#back = [undefined, ...trail.slice(0, -1)];
        this.after = trail[trail.length - 1];
    }

    /** Back to the first page, keeping the last total until a new one lands. */
    reset(): void {
        this.#back = [];
        this.after = undefined;
        this.next = undefined;
    }

    goNext(): void {
        if (this.next === undefined) return;
        this.#back = [...this.#back, this.after];
        this.after = this.next;
    }

    goPrev(): void {
        if (this.#back.length === 0) return;
        this.after = this.#back[this.#back.length - 1];
        this.#back = this.#back.slice(0, -1);
    }

    /**
     * Takes in the page that just loaded, holding `rows` rows. A later page
     * that came back empty (its last rows were deleted) steps back one page;
     * the host reloads on the `after` change.
     */
    settle(page: CursorPage, rows?: number): void {
        if (rows === 0 && this.#back.length > 0) {
            this.goPrev();
            return;
        }
        this.next = page.nextCursor || undefined;
        if (page.total !== undefined) {
            this.total = page.total;
            this.capped = page.totalCapped ?? false;
        }
    }
}
