<script lang="ts">
    import { ArrowRight } from "@lucide/svelte";
    import { goto } from "$app/navigation";
    import { Button, StatusDot } from "@runwisp/ui";

    import type { RunnerRow } from "#lib/api/overview.js";

    let {
        runners,
        total,
        online,
        enabled,
        canConnect,
        relShort,
    }: {
        runners: RunnerRow[];
        /** Every runner in the org; runners is a bounded sample. */
        total: number;
        online: number;
        enabled: number;
        canConnect: boolean;
        relShort: (date: Date, exact?: boolean) => string;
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
        const out: { label: string; rows: RunnerRow[]; queued: number }[] = [];
        for (const r of sorted) {
            let g = out.at(-1);
            if (g?.label !== r.statusLabel)
                out.push((g = { label: r.statusLabel, rows: [], queued: 0 }));
            g.rows.push(r);
            g.queued += r.queued;
        }
        return out;
    });
    const more = $derived(Math.max(0, total - Math.min(runners.length, LIMIT)));

    function detail(r: RunnerRow): string {
        return [
            r.statusLabel,
            r.lastSeen && r.statusLabel !== "Online"
                ? `last seen ${relShort(r.lastSeen, true)}`
                : null,
            `${r.taskCount} ${r.taskCount === 1 ? "task" : "tasks"}`,
            r.queued > 0 ? `${r.queued} queued` : null,
        ]
            .filter(Boolean)
            .join(" · ");
    }
</script>

<div class="lift relative rounded-[3px]">
    <section class="overflow-hidden rounded-[3px] bg-surface-raised shadow-card">
        <div class="flex items-center gap-2 border-b border-outline-faint px-4 py-3">
            <h2 class="flex-1 text-sm text-on-surface">Runners</h2>
            <span class="font-mono text-xs text-on-surface-faint tabular-nums"
                >{online}/{enabled} online</span
            >
            <a
                href="/runners"
                class="flex items-center gap-1 text-xs text-on-surface-muted hover:text-primary"
            >
                View all <ArrowRight size={12} />
            </a>
        </div>
        {#if runners.length === 0}
            <div class="space-y-3 px-4 py-8 text-center">
                <p class="text-sm text-on-surface-faint">No runners connected yet.</p>
                {#if canConnect}
                    <Button variant="primary" size="sm" onclick={() => goto("/runners/connect")}>
                        Connect runner
                    </Button>
                {/if}
            </div>
        {:else}
            <div class="divide-y divide-outline-faint">
                {#each groups as g (g.label)}
                    <div class="px-2.5 pt-2 pb-2.5">
                        <p class="mb-1 flex gap-1.5 px-1.5 text-xs text-on-surface-faint">
                            {g.label}
                            <span class="font-mono tabular-nums">· {g.rows.length}</span>
                            {#if g.queued > 0}
                                <span class="ml-auto font-mono text-warning-soft-text tabular-nums"
                                    >{g.queued} queued</span
                                >
                            {/if}
                        </p>
                        <div class="grid grid-cols-2 gap-x-2 gap-y-0.5">
                            {#each g.rows as r (r.id)}
                                <a
                                    href={`/runners/${r.id}`}
                                    title={detail(r)}
                                    class="flex min-w-0 items-center gap-2 rounded-[3px] px-1.5 py-1 text-sm text-on-surface hover:bevel-neutral"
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
                    class="block border-t border-outline-faint px-4 py-2 text-center text-xs text-on-surface-muted hover:text-primary hover:bevel-neutral"
                    >{more} more {more === 1 ? "runner" : "runners"}</a
                >
            {/if}
        {/if}
    </section>
</div>
