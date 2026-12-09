// URL sync for table filter + sort + pagination state. station-ui stays
// SvelteKit-agnostic: each *ListPage emits a `TableQuery` (its FilterBar values
// + sort + page) via onQueryChange, exactly like RunHistory already does.
// This dash-side glue mirrors that query into the URL so a list view survives
// reload and is shareable, and seeds the initial query back from the URL.
//
// The URL is a mirror, not the reactive source: read once to seed, then write
// on change with replaceState (filter tweaks shouldn't stack history, and it
// avoids a URL<->state loop). Reserved keys are sort/dir/page/size; every other
// param is a filter value. Blank/default values are omitted for clean URLs.

import { page } from "$app/state";
import { goto } from "$app/navigation";
import { isBlank, type FilterValues, type TableQuery } from "@runwisp/ui";
import { savedPageSize } from "@runwisp/station-ui";

export type { TableQuery };

// "tab" belongs to the page (which tab is open), not to the table; "after"
// (the cursors walked, see readCursors) and "removed" (the tasks list's trash
// view) are the page's place in it, written with writeTableQuery's extra.
const RESERVED = new Set(["sort", "dir", "page", "size", "tab", "after", "removed"]);

/** The list's cursor trail (CursorPages.trail) from ?after=, oldest first. */
export function readCursors(sp: Pick<URLSearchParams, "getAll"> = page.url.searchParams): string[] {
    return sp.getAll("after");
}

export interface TableDefaults {
    sortKey?: string;
    sortDir?: "asc" | "desc";
    pageSize?: number;
}

// sp: a load passes its own URL; page.url is still the previous page's then.
export function readTableQuery(
    defaults: TableDefaults = {},
    sp: Pick<URLSearchParams, "get" | "entries"> = page.url.searchParams,
): TableQuery {
    const values: FilterValues = {};
    for (const [k, v] of sp.entries()) {
        if (!RESERVED.has(k) && v) values[k] = v;
    }
    return {
        values,
        sortKey: sp.get("sort") ?? defaults.sortKey,
        sortDir: (sp.get("dir") as "asc" | "desc" | null) ?? defaults.sortDir,
        page: Number(sp.get("page")) || 1,
        pageSize: Number(sp.get("size")) || defaults.pageSize || savedPageSize(),
    };
}

// The query as URL params, minus defaults and blanks: two queries that
// serialize the same ask the API for the same rows.
function tableParams(query: TableQuery, defaults: TableDefaults): URLSearchParams {
    const sp = new URLSearchParams();
    for (const [k, v] of Object.entries(query.values)) {
        if (!isBlank(v)) sp.set(k, String(v));
    }
    if (query.sortKey && query.sortKey !== defaults.sortKey) sp.set("sort", query.sortKey);
    if (query.sortDir && query.sortDir !== defaults.sortDir) sp.set("dir", query.sortDir);
    if (query.page > 1) sp.set("page", String(query.page));
    if (query.pageSize !== (defaults.pageSize ?? savedPageSize()))
        sp.set("size", String(query.pageSize));
    return sp;
}

// A list table reports its query once on mount; when it matches the one the
// load fetched, the page keeps those rows (and their next-page cursor).
export function sameTableQuery(a: TableQuery, b: TableQuery, defaults: TableDefaults = {}) {
    return tableParams(a, defaults).toString() === tableParams(b, defaults).toString();
}

// extra: page params beside the query, such as { after: pages.trail } so back
// from a row, or a reload, returns to the same page. Blank ones are left out.
export function writeTableQuery(
    query: TableQuery,
    defaults: TableDefaults = {},
    extra: Record<string, string | string[]> = {},
): void {
    const sp = tableParams(query, defaults);
    const tab = page.url.searchParams.get("tab");
    if (tab) sp.set("tab", tab);
    for (const [k, v] of Object.entries(extra)) {
        for (const one of typeof v === "string" ? [v] : v) if (one) sp.append(k, one);
    }

    const q = sp.toString();
    const targetSearch = q ? `?${q}` : "";
    if (targetSearch !== page.url.search) {
        void goto(`${page.url.pathname}${targetSearch}`, { replace: true, reset: false });
    }
}
