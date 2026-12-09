<!--
  The task page's runners, as segments like the tab bar's: the
  runners picked are the page's scope (its runs, Run now, the menu and the
  editors). From All, a runner picks it alone; after that each one toggles,
  and one stays picked at least. A dot marks a runner with unsaved edits,
  as on the tabs.
-->
<script lang="ts">
    import type { RunnerScope } from "./types.js";

    let { scope }: { scope: RunnerScope } = $props();

    const sorted = $derived([...scope.copies].sort((a, b) => a.runnerId.localeCompare(b.runnerId)));
    const all = $derived(scope.selected.length === scope.copies.length);

    function toggle(id: string, on: boolean) {
        if (all) scope.select([id]);
        else if (on) scope.select([...scope.selected, id]);
        else if (scope.selected.length > 1) scope.select(scope.selected.filter((s) => s !== id));
    }

    const segment = (on: boolean) =>
        `inline-flex cursor-pointer items-center gap-1.5 rounded-[3px] px-2 py-0.5 font-mono text-[13px] whitespace-nowrap transition-colors disabled:cursor-default ${
            on ? "well text-on-surface" : "text-on-surface-muted hover:text-on-surface glass-hover"
        }`;
</script>

<div
    class="inline-flex flex-wrap gap-0.5"
    role="group"
    aria-label="Runners"
>
    {#if scope.copies.length > 1}
        <button
            type="button"
            aria-pressed={all}
            disabled={all}
            title="Pick every runner"
            class={segment(all)}
            onclick={() => scope.select(sorted.map((c) => c.runnerId))}
        >
            All
        </button>
    {/if}
    {#each sorted as copy (copy.id)}
        {@const on = !all && scope.selected.includes(copy.runnerId)}
        {@const edited = scope.drafts.edited.includes(copy.runnerId)}
        <button
            type="button"
            aria-pressed={on}
            disabled={on && scope.selected.length === 1}
            title="{all ? 'Pick only' : on ? 'Drop' : 'Pick'} {copy.runnerId}{edited
                ? ' · unsaved edits'
                : ''}{copy.source === 'toml' ? ' · from its runwisp.toml' : ''}"
            class={segment(on)}
            onclick={() => toggle(copy.runnerId, !on)}
        >
            {copy.runnerId}
            {#if edited}
                <span class="bg-warning-surface h-1.5 w-1.5 rounded-full" aria-label="Unsaved edits"
                ></span>
            {/if}
        </button>
    {/each}
</div>
