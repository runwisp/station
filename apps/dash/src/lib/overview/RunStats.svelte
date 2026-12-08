<script lang="ts">
    import { formatDuration } from "@runwisp/ui/utils/format.js";
    import { StatusDot } from "@runwisp/ui";

    import { TaskRef } from "@runwisp/station-ui";
    import type { RunRow, RunSummary } from "#lib/api/overview.js";

    let {
        summary,
        runs,
        serviceTotal,
        offlineCount,
        relShort,
    }: {
        summary: RunSummary;
        /** Newest first; drawn oldest → newest in the history strip. */
        runs: RunRow[];
        /** Running services, counted out of summary.active. */
        serviceTotal: number;
        offlineCount: number;
        /** Terse relative time; reads the page clock so it ticks. */
        relShort: (date: Date) => string;
    } = $props();

    const successPct = $derived(
        summary.successRate == null ? null : Math.round(summary.successRate * 1000) / 10,
    );
    // The window's total also holds runs still in flight, stopped or skipped:
    // neither success nor failure, so they stay out of the bar and the rate.
    const other = $derived(Math.max(0, summary.total - summary.succeeded - summary.failed));
    // Services always run; they have their own card. active also counts
    // dispatched and stopping runs, so clamp rather than show a negative.
    const inProgress = $derived(Math.max(0, summary.active - serviceTotal));
    const blocked = $derived(summary.pending > 0 && offlineCount > 0);

    const history = $derived(runs.toReversed());
    const historyFailed = $derived(history.filter((r) => r.status === "failed").length);

    // The bar under the pointer drives the readout line; null shows the strip's
    // own caption.
    let hovered = $state<RunRow | null>(null);

    // Status is the only encoding in the strip, so it uses the reserved status
    // tones: success recedes, failures and live work stand out.
    function barClass(status: RunRow["status"]): string {
        switch (status) {
            case "success":
                return "bg-success-surface/45";
            case "failed":
                return "bg-danger-surface";
            case "running":
            case "paused":
                return "bg-primary";
            default:
                return "bg-outline-hover";
        }
    }

    // The finished runs' split, the rate drawn as a bar, in the strip's own
    // colours so the two read as one legend.
    const split = $derived(
        [
            { n: summary.succeeded, label: "succeeded", cls: barClass("success") },
            { n: summary.failed, label: "failed", cls: barClass("failed") },
        ].filter((s) => s.n > 0),
    );
</script>

<!-- Two clocks, two halves: what the window added up to, and what is live
     right now. Five equal tiles flattened that into one row of numbers. -->
<section class="lift relative rounded-[3px] bg-surface-raised shadow-card">
    <div class="grid lg:grid-cols-[minmax(0,1fr)_auto]">
        <div class="min-w-0 p-4 lg:px-5">
            <p class="text-xs text-on-surface-muted">Last {summary.windowHours}h</p>
            <p class="mt-1 flex items-baseline gap-2">
                <span class="font-mono text-3xl font-semibold text-on-surface tabular-nums"
                    >{successPct == null ? "—" : `${successPct}%`}</span
                >
                <span class="text-sm text-on-surface-muted">
                    {#if successPct == null}
                        nothing finished yet
                    {:else}
                        of {summary.succeeded + summary.failed} finished runs succeeded
                    {/if}
                </span>
            </p>
            {#if split.length > 0}
                <div
                    class="mt-3 flex h-2 gap-0.5"
                    role="img"
                    aria-label="{summary.succeeded} succeeded, {summary.failed} failed"
                >
                    {#each split as s (s.label)}
                        <span class="rounded-[2px] {s.cls}" style:flex-grow={s.n}></span>
                    {/each}
                </div>
            {/if}
            <p class="mt-2 flex flex-wrap gap-x-4 gap-y-1 text-xs text-on-surface-muted">
                {#each split as s (s.label)}
                    <span class="flex items-center gap-1.5">
                        <span class="size-2 rounded-[2px] {s.cls}"></span>
                        <span class="font-mono tabular-nums">{s.n}</span>
                        {s.label}
                    </span>
                {/each}
                {#if summary.lastFailureAt}
                    <span>last failure {relShort(summary.lastFailureAt)}</span>
                {/if}
                {#if summary.avgSuccessDurationMs != null}
                    <span title="Average of the successful runs; failures often stop early"
                        >avg duration <span class="font-mono tabular-nums"
                            >{formatDuration(summary.avgSuccessDurationMs)}</span
                        ></span
                    >
                {/if}
                <span class="text-on-surface-faint lg:ml-auto">
                    {summary.total} started{other > 0
                        ? `, ${other} still running, stopped or skipped`
                        : ""}
                </span>
            </p>
        </div>

        <div
            class="flex gap-8 border-outline-faint p-4 max-lg:border-t lg:border-l lg:px-6"
            aria-label="Right now"
        >
            {@render now(
                String(inProgress),
                "in progress",
                serviceTotal > 0 ? `+ ${serviceTotal} services up` : "nothing else running",
                inProgress > 0,
            )}
            {@render now(
                String(summary.pending),
                "queued",
                summary.pending === 0
                    ? "backlog clear"
                    : blocked
                      ? "blocked by offline runner"
                      : "waiting to dispatch",
                false,
                blocked,
            )}
        </div>
    </div>

    {#if history.length > 0}
        <div class="border-t border-outline-faint px-4 pt-3 pb-4 lg:px-5">
            <p class="flex h-5 items-center gap-2 text-xs text-on-surface-muted" aria-live="polite">
                {#if hovered}
                    <TaskRef
                        runnerId={hovered.runnerId}
                        name={hovered.name}
                        class="font-medium text-on-surface"
                    />
                    <span class="shrink-0 text-on-surface-faint tabular-nums">{hovered.number}</span
                    >
                    <span class="text-on-surface-faint">·</span>
                    <span>{hovered.statusLabel}</span>
                    {#if hovered.durationMs > 0}
                        <span class="text-on-surface-faint">·</span>
                        <span class="font-mono tabular-nums"
                            >{formatDuration(hovered.durationMs)}</span
                        >
                    {/if}
                    <span class="text-on-surface-faint">·</span>
                    <span>{relShort(hovered.startedAt)}</span>
                {:else}
                    Last {history.length} runs
                    <span class="text-on-surface-faint">·</span>
                    {historyFailed} failed
                {/if}
            </p>
            <!-- One bar per run, oldest left, each linking to its run. Hover reads
                 it out above; the activity list below is the keyboard-reachable
                 equivalent, so the bars stay out of the tab order. -->
            <div
                class="mt-2 flex h-6 items-stretch gap-0.5"
                role="group"
                aria-label="Last {history.length} runs, {historyFailed} failed"
                onmouseleave={() => (hovered = null)}
            >
                {#each history as run (run.id)}
                    <a
                        href={`/tasks/${run.taskId}/runs/${run.id}`}
                        tabindex="-1"
                        aria-label="{run.name} {run.number}, {run.statusLabel}"
                        class="min-w-px flex-1 rounded-[2px] {barClass(run.status)} {hovered &&
                        hovered !== run
                            ? 'opacity-50'
                            : ''}"
                        onmouseenter={() => (hovered = run)}
                    ></a>
                {/each}
            </div>
            <div class="mt-1.5 flex justify-between text-[11px] text-on-surface-faint">
                <span>{relShort(history[0].startedAt)}</span>
                <span>now</span>
            </div>
        </div>
    {/if}
</section>

{#snippet now(value: string, label: string, sub: string, live: boolean, crit = false)}
    <div class="min-w-0">
        <p class="flex items-center gap-1.5 text-xs text-on-surface-muted">
            {#if live}<StatusDot tone="primary" pulse />{/if}
            {label}
        </p>
        <p
            class="mt-1 font-mono text-3xl font-semibold tabular-nums {crit
                ? 'text-danger-soft-text'
                : 'text-on-surface'}"
        >
            {value}
        </p>
        <p class="mt-0.5 text-xs whitespace-nowrap text-on-surface-faint">{sub}</p>
    </div>
{/snippet}
