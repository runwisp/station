<!-- One of the operator's lists: a search box over a keyset-paged table. -->
<script lang="ts" generics="T extends { id: string }">
    import { errorMessage } from "#lib/api/errors.js";
    import { DataGrid, ErrorState, SearchInput, type Column } from "@runwisp/ui";
    import {
        CursorPager,
        CursorPages,
        pagerVisible,
        savedPageSize,
        type CursorPage,
    } from "@runwisp/station-ui";
    import { untrack } from "svelte";

    let {
        title,
        columns,
        initial,
        load,
    }: {
        title: string;
        columns: Column<T>[];
        /** The first page, when the page's load brought it. */
        initial?: (CursorPage & { rows: T[] }) | null;
        load: (
            q: string,
            after: string | undefined,
            limit: number,
        ) => Promise<CursorPage & { rows: T[] }>;
    } = $props();

    const pages = new CursorPages();
    let q = $state("");
    let pageSize = $state(savedPageSize());
    let rows = $state<T[]>([]);
    let error = $state<string | null>(null);
    let seq = 0;

    async function reload() {
        const mine = ++seq;
        try {
            const page = await load(q.trim(), pages.after, pageSize);
            if (mine !== seq) return;
            rows = page.rows;
            pages.settle(page, rows.length);
            error = null;
        } catch (err) {
            if (mine === seq)
                error = errorMessage(err, `Couldn't load the ${title.toLowerCase()}.`);
        }
    }

    // A new search or page size starts over at the first page.
    $effect(() => {
        void [q, pageSize];
        untrack(() => pages.reset());
    });
    // The first time, take the page's load instead when it brought the page.
    let first = untrack(() => initial);
    $effect(() => {
        void [q, pageSize, pages.after];
        untrack(() => {
            if (!first) return void reload();
            rows = first.rows;
            pages.settle(first, rows.length);
            first = null;
        });
    });
</script>

<section class="space-y-3">
    <div class="flex items-center justify-between gap-4">
        <h2 class="shrink-0 text-sm font-semibold text-on-surface">
            {title}{pages.total === undefined
                ? ""
                : ` (${pages.total.toLocaleString()}${pages.capped ? "+" : ""})`}
        </h2>
        <div class="w-64 min-w-0" role="search" aria-label={title}>
            <SearchInput bind:value={q} placeholder="Search" />
        </div>
    </div>
    {#if error}
        <ErrorState
            title="Couldn't load the {title.toLowerCase()}"
            message={error}
            onRetry={reload}
        />
    {:else}
        <DataGrid
            footer={pagerVisible(pages, rows.length) ? pager : undefined}
            {columns}
            data={rows}
            rowKey="id"
        ></DataGrid>
    {/if}
</section>

{#snippet pager()}
    <CursorPager {pages} count={rows.length} bind:pageSize />
{/snippet}
