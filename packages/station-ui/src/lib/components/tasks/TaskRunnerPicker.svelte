<!--
  The task page's runners: one toggle per runner the task is on. The runners
  picked are the page's scope (its runs, Run now, the menu and the editors);
  one stays picked at least. A pencil marks a runner with unsaved edits.
-->
<script lang="ts">
    import { Pencil, Plus, Server } from "@lucide/svelte";
    import { getStatusDisplay } from "./status-display.js";
    import type { RunnerScope } from "./types.js";

    let { scope }: { scope: RunnerScope } = $props();

    const sorted = $derived([...scope.copies].sort((a, b) => a.runnerId.localeCompare(b.runnerId)));
    const all = $derived(scope.selected.length === scope.copies.length);

    function toggle(id: string, on: boolean) {
        if (on) scope.select([...scope.selected, id]);
        else if (scope.selected.length > 1) scope.select(scope.selected.filter((s) => s !== id));
    }
</script>

<div class="flex flex-wrap items-center gap-1.5" role="group" aria-label="Runners">
    <Server size={14} class="mr-0.5 opacity-60" strokeWidth={2} />
    {#each sorted as copy (copy.id)}
        {@const on = scope.selected.includes(copy.runnerId)}
        {@const status = getStatusDisplay(copy.lastRunStatus)}
        {@const edited = scope.drafts.edited.includes(copy.runnerId)}
        <button
            type="button"
            aria-pressed={on}
            disabled={on && scope.selected.length === 1}
            title="{copy.lastRunStatus ? `Last run: ${status.label}` : 'No runs yet'}{edited
                ? ' · unsaved edits'
                : ''}{copy.source === 'toml' ? ' · from its runwisp.toml' : ''}"
            class="flex items-center gap-1.5 rounded-[3px] border px-2 py-0.5 font-mono text-[13px] {on
                ? 'border-primary bg-primary/10 text-primary'
                : 'border-outline text-on-surface-muted hover:text-on-surface'}"
            onclick={() => toggle(copy.runnerId, !on)}
        >
            <span
                class="h-2 w-2 shrink-0 rounded-full {copy.lastRunStatus
                    ? status.dotColor
                    : 'bg-on-surface-faint'}"
            ></span>
            {copy.runnerId}
            {#if edited}<Pencil size={11} aria-label="Unsaved edits" />{/if}
        </button>
    {/each}
    {#if scope.copies.length > 2 && !all}
        <button
            type="button"
            class="text-primary px-1 text-xs font-medium hover:underline"
            onclick={() => scope.select(sorted.map((c) => c.runnerId))}
        >
            All
        </button>
    {/if}
    {#if scope.onAddRunner}
        <button
            type="button"
            class="text-on-surface-muted hover:text-on-surface flex items-center gap-1 px-1 text-xs"
            onclick={scope.onAddRunner}
        >
            <Plus size={13} /> Add to runner
        </button>
    {/if}
</div>
