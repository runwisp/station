<!-- The task page's runner scope: the task on all its runners, or on one. -->
<script lang="ts">
    import { Dropdown, Separator } from "@runwisp/ui";
    import { Check, ChevronDown, Plus, Server } from "@lucide/svelte";
    import { getStatusDisplay } from "./status-display.js";
    import type { RunnerScope } from "./types.js";

    let { scope }: { scope: RunnerScope } = $props();

    const current = $derived(scope.copies[0]);
    const many = $derived(scope.copies.length > 1);
    const sorted = $derived([...scope.copies].sort((a, b) => a.runnerId.localeCompare(b.runnerId)));
    const item =
        "mx-1 flex items-center gap-3 rounded-[3px] px-3 py-2 font-mono text-sm text-on-surface-muted hover:text-on-surface hover:bevel-neutral";
</script>

<!-- Keyed on the copy on screen: a pick navigates within this page, which
     must close the menu. -->
{#key `${current.id}:${scope.all}`}
    <Dropdown align="left" triggerLabel="Pick the runner" size="sm">
        {#snippet trigger()}
            <span class="flex items-center gap-1.5 font-mono text-[13px]">
                <Server size={14} class="opacity-60" strokeWidth={2} />
                {scope.all ? `All runners (${scope.copies.length})` : current.runnerId}
                <ChevronDown size={14} class="opacity-60" />
            </span>
        {/snippet}
        {#if many}
            <a href="/tasks/{current.id}?runners=all" role="menuitem" class={item}>
                All runners ({scope.copies.length})
                {#if scope.all}<Check size={16} class="text-primary ml-auto" />{/if}
            </a>
            <Separator class="my-1" />
        {/if}
        {#each sorted as copy (copy.id)}
            {@const status = getStatusDisplay(copy.lastRunStatus)}
            <a href="/tasks/{copy.id}" role="menuitem" class={item}>
                <span
                    class="h-2 w-2 shrink-0 rounded-full {copy.lastRunStatus
                        ? status.dotColor
                        : 'bg-on-surface-faint'}"
                    title={copy.lastRunStatus ? `Last run: ${status.label}` : "No runs yet"}
                ></span>
                {copy.runnerId}
                {#if !scope.all && copy.id === current.id}
                    <Check size={16} class="text-primary ml-auto" />
                {/if}
            </a>
        {/each}
        {#if scope.onAddRunner}
            <Separator class="my-1" />
            <button
                type="button"
                role="menuitem"
                class="{item} box-border w-full max-w-[calc(100%-8px)] text-left"
                onclick={scope.onAddRunner}
            >
                <Plus size={16} class="opacity-70" /> Add to runner…
            </button>
        {/if}
    </Dropdown>
{/key}
