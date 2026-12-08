<!-- Previous / Next for a cursor-paged list, with the first page's total.
     There are no page numbers to jump to: a keyset list only knows the way
     forward and the cursors it has walked. -->
<script lang="ts" module>
    import type { CursorPages as Pages } from "../../utils/cursor-pages.svelte.js";
    import { PAGE_SIZES as SIZES } from "../../utils/page-size.js";

    /** Whether the pager has anything to show; pass the grid no footer when
     *  it doesn't, or the grid draws an empty bordered strip. */
    export function pagerVisible(pages: Pages, count: number, pageSizeOptions = SIZES): boolean {
        return pages.index > 0 || pages.next !== undefined || count > Math.min(...pageSizeOptions);
    }
</script>

<script lang="ts">
    import { Button } from "@runwisp/ui";
    import type { CursorPages } from "../../utils/cursor-pages.svelte.js";
    import { PAGE_SIZES, savedPageSize, savePageSize } from "../../utils/page-size.js";

    let {
        pages,
        count,
        pageSize = $bindable(savedPageSize()),
        pageSizeOptions = PAGE_SIZES,
    }: {
        pages: CursorPages;
        /** Rows on the page on screen. */
        count: number;
        pageSize?: number;
        pageSizeOptions?: number[];
    } = $props();

    const start = $derived(count === 0 ? 0 : pages.index * pageSize + 1);
    const end = $derived(pages.index * pageSize + count);
    const totalLabel = $derived(
        pages.total === undefined
            ? ""
            : ` of ${pages.total.toLocaleString()}${pages.capped ? "+" : ""}`,
    );
</script>

{#if pagerVisible(pages, count, pageSizeOptions)}
    <div class="flex flex-col gap-4 sm:flex-row sm:items-center sm:justify-between">
        <div class="text-on-surface-muted flex items-center gap-4 font-mono text-sm">
            <span>{count === 0 ? "No results" : `Showing ${start}–${end}${totalLabel}`}</span>
            <label class="flex items-center gap-2">
                <span>Rows per page</span>
                <select
                    bind:value={pageSize}
                    onchange={() => {
                        savePageSize(pageSize);
                        pages.reset();
                    }}
                    class="border-outline bg-surface-raised text-on-surface-muted hover:border-outline-hover focus:border-ring focus:ring-ring rounded-[3px] border py-1 pl-2 font-mono text-sm focus:ring-1 focus:outline-none"
                >
                    {#each pageSizeOptions as size (size)}
                        <option value={size}>{size}</option>
                    {/each}
                </select>
            </label>
        </div>
        <div class="flex items-center gap-2">
            <Button
                variant="secondary"
                size="xs"
                disabled={pages.index === 0}
                onclick={() => pages.goPrev()}>Prev</Button
            >
            <div class="text-on-surface-muted min-w-[4rem] text-center font-mono text-xs">
                Page {pages.index + 1}
            </div>
            <Button
                variant="secondary"
                size="xs"
                disabled={pages.next === undefined}
                onclick={() => pages.goNext()}>Next</Button
            >
        </div>
    </div>
{/if}
