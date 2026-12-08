<script lang="ts">
    import { ArrowRight } from "@lucide/svelte";
    import { StatusDot } from "@runwisp/ui";

    import type { RunRow } from "#lib/api/overview.js";

    let {
        services,
        total,
        now,
    }: {
        /** Running service runs, newest start first. */
        services: RunRow[];
        /** Every running service; services may stop short of it. */
        total: number;
        /** The page clock, so uptimes tick. */
        now: number;
    } = $props();

    // Collapsed, the card shows this many, plus any fresh one past it.
    const LIMIT = 8;
    // A service up for less than this was just deployed or just came back
    // from a crash; either way it's the one worth a glance.
    const FRESH_MS = 3_600_000;
    const STORAGE_KEY = "overview.services.expanded";

    let expanded = $state(localStorage.getItem(STORAGE_KEY) === "1");
    function toggle() {
        expanded = !expanded;
        localStorage.setItem(STORAGE_KEY, expanded ? "1" : "0");
    }

    const isFresh = (r: RunRow) => now - r.startedAt.getTime() < FRESH_MS;

    // Grouped by runner, so the runner name shows once. Services arrive newest
    // first, so groups sort by their freshest service and rows keep that order.
    const groups = $derived.by(() => {
        let budget = expanded ? Infinity : LIMIT;
        // eslint-disable-next-line svelte/prefer-svelte-reactivity -- local to this derived, rebuilt on every change
        const byRunner = new Map<string, { total: number; rows: RunRow[] }>();
        for (const r of services) {
            let g = byRunner.get(r.runnerId);
            if (!g) byRunner.set(r.runnerId, (g = { total: 0, rows: [] }));
            g.total++;
            if (budget-- > 0 || isFresh(r)) g.rows.push(r);
        }
        return [...byRunner].filter(([, g]) => g.rows.length > 0);
    });
    const hidden = $derived(services.length - groups.reduce((n, [, g]) => n + g.rows.length, 0));

    // Terse uptime: "45s", "38m", "13h", "11d". The exact start is in the tooltip.
    function uptime(start: Date): string {
        const s = Math.max(0, Math.floor((now - start.getTime()) / 1000));
        if (s < 60) return `${s}s`;
        const m = Math.floor(s / 60);
        if (m < 60) return `${m}m`;
        const h = Math.floor(m / 60);
        if (h < 48) return `${h}h`;
        return `${Math.floor(h / 24)}d`;
    }
</script>

<div class="lift relative rounded-[3px]">
    <section class="overflow-hidden rounded-[3px] bg-surface-raised shadow-card">
        <div class="flex items-center gap-2 border-b border-outline-faint px-4 py-3">
            <h2 class="flex-1 text-sm text-on-surface">Services</h2>
            <span class="font-mono text-xs text-on-surface-faint tabular-nums">{total} up</span>
            <a
                href="/runs?trigger=service&status=running"
                class="flex items-center gap-1 text-xs text-on-surface-muted hover:text-primary"
            >
                View all <ArrowRight size={12} />
            </a>
        </div>
        <div class="divide-y divide-outline-faint">
            {#each groups as [runnerId, g] (runnerId)}
                <div class="px-2.5 pt-2 pb-2.5">
                    <a
                        href={`/runners/${runnerId}`}
                        class="mb-1 block truncate px-1.5 font-mono text-xs text-on-surface-faint hover:text-primary"
                        >{runnerId} · {g.total}</a
                    >
                    <div class="grid grid-cols-2 gap-x-2 gap-y-0.5">
                        {#each g.rows as row (row.id)}
                            {@const fresh = isFresh(row)}
                            <a
                                href={`/tasks/${row.taskId}/runs/${row.id}`}
                                title={`Started ${row.startedAt.toLocaleString()} · run ${row.number}`}
                                class={[
                                    "flex min-w-0 items-center gap-2 rounded-[3px] px-1.5 py-1 text-sm",
                                    fresh
                                        ? "text-info-soft-text bevel-info-soft-text"
                                        : "text-on-surface hover:bevel-neutral",
                                ]}
                            >
                                <StatusDot tone="primary" />
                                <span class="min-w-0 flex-1 truncate">{row.name}</span>
                                <span
                                    class={[
                                        "shrink-0 font-mono text-xs tabular-nums",
                                        fresh ? "font-medium" : "text-on-surface-faint",
                                    ]}>{uptime(row.startedAt)}</span
                                >
                            </a>
                        {/each}
                    </div>
                </div>
            {/each}
        </div>
        {#if services.length > LIMIT && (expanded || hidden > 0)}
            <button
                type="button"
                onclick={toggle}
                class="w-full border-t border-outline-faint px-4 py-2 text-xs text-on-surface-muted hover:text-primary hover:bevel-neutral"
            >
                {expanded ? "Show less" : `Show all ${services.length} · ${hidden} more`}
            </button>
        {/if}
    </section>
</div>
