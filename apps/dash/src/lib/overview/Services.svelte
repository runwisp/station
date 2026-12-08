<script lang="ts">
    import { StatusDot } from "@runwisp/ui";

    import PanelHead from "./PanelHead.svelte";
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

    // Fresh only stands out while it's the exception: after a reboot or a
    // redeploy every service is fresh, and marking all of them (or showing
    // all of them past LIMIT) says nothing.
    const freshCount = $derived(
        services.filter((r) => now - r.startedAt.getTime() < FRESH_MS).length,
    );
    const isFresh = (r: RunRow) =>
        freshCount * 2 < services.length && now - r.startedAt.getTime() < FRESH_MS;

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
        <div class="px-5 pt-6 pb-1">
            <PanelHead
                title="Services"
                meta="{total} up"
                href="/runs?trigger=service&status=running"
            />
        </div>
        <div class="px-2.5 pb-3">
            {#each groups as [runnerId, g] (runnerId)}
                <div class="pt-3">
                    <a
                        href={`/runners/${runnerId}`}
                        class="mb-1 block truncate px-2.5 font-mono text-xs text-on-surface-faint hover:text-primary"
                        >{runnerId} · {g.total}</a
                    >
                    <div class="grid grid-cols-2 gap-x-2 gap-y-0.5">
                        {#each g.rows as row (row.id)}
                            {@const fresh = isFresh(row)}
                            <a
                                href={`/tasks/${row.taskId}/runs/${row.id}`}
                                title={`Started ${row.startedAt.toLocaleString()} · run ${row.number}`}
                                class={[
                                    "flex min-w-0 items-center gap-2 rounded-[3px] px-2.5 py-1 text-sm",
                                    "text-on-surface hover:bevel-neutral",
                                ]}
                            >
                                <StatusDot tone="primary" />
                                <span class="min-w-0 flex-1 truncate">{row.name}</span>
                                <span
                                    class={[
                                        "shrink-0 font-mono text-xs tabular-nums",
                                        fresh
                                            ? "font-medium text-primary"
                                            : "text-on-surface-faint",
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
                class="mx-2.5 mb-2.5 w-[calc(100%-1.25rem)] rounded-[3px] px-2.5 py-1.5 font-mono text-xs text-on-surface-muted hover:text-on-surface hover:bevel-neutral"
            >
                {expanded ? "Show less" : `Show all ${services.length} · ${hidden} more`}
            </button>
        {/if}
    </section>
</div>
