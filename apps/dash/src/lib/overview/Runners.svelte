<script lang="ts">
    import { Card, EmptyState, LinkButton, StatusDot } from "@runwisp/ui";
    import { formatRelativeCompact } from "@runwisp/ui/utils/format.js";

    import PanelHead from "./PanelHead.svelte";
    import type { RunnerRow } from "#lib/api/overview.js";

    let {
        runners,
        total,
        online,
        enabled,
        canConnect,
        now,
    }: {
        runners: RunnerRow[];
        /** Every runner in the org; runners is a bounded sample. */
        total: number;
        online: number;
        enabled: number;
        canConnect: boolean;
        /** The page clock, so "last seen" ticks. */
        now: Date;
    } = $props();

    // A chip each; the rest are a click away on the runners page.
    const LIMIT = 12;
    // Up first, then what blocks work, then what was never set up or is off.
    const ORDER = ["Online", "Offline", "Not connected yet", "Disabled"];
    const rank = (label: string) => (ORDER.includes(label) ? ORDER.indexOf(label) : ORDER.length);

    const groups = $derived.by(() => {
        const sorted = runners
            .toSorted((a, b) => rank(a.statusLabel) - rank(b.statusLabel) || b.queued - a.queued)
            .slice(0, LIMIT);
        const out: { label: string; rows: RunnerRow[] }[] = [];
        for (const r of sorted) {
            let g = out.at(-1);
            if (g?.label !== r.statusLabel) out.push((g = { label: r.statusLabel, rows: [] }));
            g.rows.push(r);
        }
        return out;
    });
    const more = $derived(Math.max(0, total - Math.min(runners.length, LIMIT)));

    function detail(r: RunnerRow): string {
        return [
            r.statusLabel,
            r.lastSeen && r.statusLabel !== "Online"
                ? `last seen ${formatRelativeCompact(r.lastSeen, now)} ago`
                : null,
            `${r.taskCount} ${r.taskCount === 1 ? "task" : "tasks"}`,
            r.queued > 0 ? `${r.queued} queued` : null,
        ]
            .filter(Boolean)
            .join(" · ");
    }
</script>

<div class="lift relative rounded-[3px]">
    <Card padding="none">
        <div class="px-5 pt-6 pb-1">
            <PanelHead title="Runners" meta="{online}/{enabled} online" href="/runners" />
        </div>
        {#if runners.length === 0}
            <EmptyState title="No runners yet">
                {#snippet actions()}
                    {#if canConnect}
                        <LinkButton variant="secondary" size="sm" href="/runners/connect"
                            >Connect runner</LinkButton
                        >
                    {/if}
                {/snippet}
            </EmptyState>
        {:else}
            <div class="px-2.5 pb-3">
                {#each groups as g (g.label)}
                    <div class="pt-3">
                        <p class="mb-1 flex gap-1.5 px-2.5 font-mono text-xs text-on-surface-faint">
                            {g.label}
                            <!-- Queued runs show on each runner's chip, not again here. -->
                            <span class="font-mono tabular-nums">· {g.rows.length}</span>
                        </p>
                        <div class="grid grid-cols-2 gap-x-2 gap-y-0.5">
                            {#each g.rows as r (r.id)}
                                <a
                                    href={`/runners/${r.id}`}
                                    title={detail(r)}
                                    class="flex min-w-0 items-center gap-2 rounded-[3px] px-2.5 py-1 text-sm text-on-surface hover:bevel-neutral"
                                >
                                    <StatusDot tone={r.tone} />
                                    <span class="min-w-0 flex-1 truncate font-mono">{r.id}</span>
                                    {#if r.queued > 0}
                                        <span
                                            class="shrink-0 rounded-[3px] px-1.5 font-mono text-xs text-warning-soft-text tabular-nums bevel-warning-soft-text"
                                            >{r.queued}</span
                                        >
                                    {/if}
                                </a>
                            {/each}
                        </div>
                    </div>
                {/each}
            </div>
            {#if more > 0}
                <a
                    href="/runners"
                    class="mx-2.5 mb-2.5 block rounded-[3px] px-2.5 py-1.5 text-center font-mono text-xs text-on-surface-muted hover:text-on-surface hover:bevel-neutral"
                    >{more} more {more === 1 ? "runner" : "runners"}</a
                >
            {/if}
        {/if}
    </Card>
</div>
