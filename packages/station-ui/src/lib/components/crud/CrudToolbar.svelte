<script lang="ts">
    import type { Snippet } from "svelte";
    import { Button } from "@runwisp/ui";

    interface Props {
        selectedCount?: number;
        onClearSelection?: () => void;
        filters?: Snippet;
        actions?: Snippet;
        bulkActions?: Snippet<[number]>;
        class?: string;
    }

    let {
        selectedCount = 0,
        onClearSelection,
        filters,
        actions,
        bulkActions,
        class: className = "",
    }: Props = $props();
</script>

<div class="relative min-h-[3.5rem] {className}">
    {#if selectedCount > 0}
        <div
            class="border-primary-soft-border bg-primary-soft text-primary-soft-text absolute inset-0 z-10 flex items-center justify-between rounded-[3px] border px-3 py-2"
        >
            <div class="flex items-center gap-4">
                <div class="bg-primary/10 flex items-center gap-2 rounded-[3px] px-3 py-1.5">
                    <span class="text-primary-soft-text font-semibold">{selectedCount}</span>
                    <span class="text-primary text-sm">selected</span>
                </div>
                {#if onClearSelection}
                    <div class="bg-primary-soft-border h-4 w-px"></div>
                    <Button
                        variant="ghost"
                        size="sm"
                        onclick={onClearSelection}
                        class="text-primary-soft-text hover:bg-primary/10"
                        aria-label="Clear selection"
                    >
                        Clear
                    </Button>
                {/if}
            </div>

            <div class="flex items-center gap-2">
                {#if bulkActions}
                    {@render bulkActions(selectedCount)}
                {/if}
            </div>
        </div>
    {:else}
        <div class="row flex flex-wrap items-center justify-between gap-3 py-2">
            <div class="filters flex flex-wrap items-center gap-3">
                {#if filters}
                    {@render filters()}
                {/if}
            </div>
            <div class="actions flex items-center gap-2">
                {#if actions}
                    {@render actions()}
                {/if}
            </div>
        </div>
    {/if}
</div>

<style>
    /* On a phone the search field and the actions share the first row, and the
       filters follow under them. The search field sits inside FilterBar, so both
       wrappers step aside (contents) and everything wraps in one row box. */
    @media (width < 40rem) {
        .row {
            justify-content: flex-start;
            /* The break below is a line of its own: two gaps make one. */
            row-gap: 6px;
        }
        .row::after {
            content: "";
            order: 1;
            flex-basis: 100%;
        }
        .actions {
            margin-left: auto;
        }
        .filters,
        .filters > :global(.flex-wrap) {
            display: contents;
        }
        .filters > :global(*),
        .filters > :global(.flex-wrap > *) {
            order: 2;
        }
        /* The task and runner pickers. */
        .filters > :global(div:not(.flex-wrap)) {
            flex: 1 1 0;
            width: auto;
            min-width: 8rem;
        }
        /* SearchInput. */
        .filters > :global(.flex-wrap > .relative.w-full) {
            order: 0;
            flex: 1 1 0;
            width: auto;
            min-width: 8rem;
        }
    }
</style>
