<!--
  Strips about the run rather than its outcome: it is in the trash, or it is
  a service instance's run that has since been replaced by a newer one.
-->
<script lang="ts">
    import { ArrowRight, Info, Trash2 } from "@lucide/svelte";
    import { formatRelativeTime } from "@runwisp/ui";
    import type { TaskRun } from "./types.js";

    interface Props {
        run: TaskRun;
        now: Date;
        onRestore?: () => void;
        restoring?: boolean;
        /** The instance's current run, when this ended service run was replaced. */
        currentHref?: string | null;
        /** The service is crash-looping: failed starts in a row. */
        crashRestarts?: number | null;
    }

    let {
        run,
        now,
        onRestore,
        restoring = false,
        currentHref = null,
        crashRestarts = null,
    }: Props = $props();

    const strip =
        "border-outline-faint flex flex-wrap items-center gap-x-3 gap-y-1 border-b px-4 py-2 text-xs md:px-6";
</script>

{#if run.deletedAt}
    <div class="{strip} bg-surface-sunken/60">
        <Trash2 size={13} class="text-on-surface-muted shrink-0" aria-hidden="true" />
        <span class="text-on-surface"
            >Moved to the trash {formatRelativeTime(run.deletedAt, now)}.</span
        >
        {#if onRestore}
            <button
                type="button"
                class="text-primary ml-auto cursor-pointer font-medium hover:underline disabled:opacity-50"
                disabled={restoring}
                onclick={onRestore}>Restore</button
            >
        {/if}
    </div>
{/if}

{#if currentHref}
    <div class="{strip} bg-info-soft/60">
        <Info size={14} class="text-info-soft-text shrink-0" />
        <span class="text-info-soft-text font-semibold">A newer run replaced this one</span>
        <span class="text-on-surface-muted"
            >{crashRestarts
                ? `It has failed to stay up ${crashRestarts} times in a row.`
                : "The runner started it again after this run ended."}</span
        >
        <a
            class="text-primary ml-auto inline-flex items-center gap-1 font-medium hover:underline"
            href={currentHref}>Open current run <ArrowRight size={13} /></a
        >
    </div>
{/if}
