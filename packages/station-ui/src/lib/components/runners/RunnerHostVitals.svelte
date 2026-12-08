<!--
  Live vitals for a single-host runner: real values from the latest heartbeat
  snapshot (CPU, memory, daemon uptime) plus a plain "running now" count. A host
  is a machine, not a capacity pool, so there is no slot fraction here. Rendered
  only when a snapshot is on hand; the caller hides this whole panel offline.
-->

<script lang="ts">
    import type { Snippet } from "svelte";
    import { Card, Progress, Separator, TickingNow } from "@runwisp/ui";
    import { formatBytes } from "@runwisp/ui/utils/format.js";
    import { formatRelativeCompact } from "@runwisp/ui";
    import type { RunnerSystemStats } from "./types.js";

    interface Props {
        stats: RunnerSystemStats;
        /** Runs currently running on this host (real, from active rows). */
        runningNow: number;
        /** Services with an instance up; shown beside the runs when any. */
        runningServices?: number;
        /** Epoch ms of the newest live heartbeat, the same source RunnerConnectivity shows. */
        heartbeatAt?: number;
        /** The capacity-limit editor, shown under the running-now count it caps. */
        settings?: Snippet;
    }

    let { stats, runningNow, runningServices = 0, heartbeatAt, settings }: Props = $props();

    // 1s clock so "heartbeat Xs ago" counts up live, matching RunnerConnectivity.
    const clock = new TickingNow(1000);
    $effect(() => clock.start());
    const heartbeatLabel = $derived.by(() => {
        void clock.now;
        return formatRelativeCompact(heartbeatAt ?? stats.reportedAt);
    });

    const cpuPct = $derived(Math.max(0, Math.min(100, stats.cpuUsage)));
    const memPct = $derived(Math.max(0, Math.min(100, stats.memUsage)));

    function barVariant(pct: number): "danger" | "warning" | "default" {
        if (pct >= 90) return "danger";
        if (pct >= 70) return "warning";
        return "default";
    }
</script>

<Card padding="none" class="flex h-full flex-col">
    <div class="flex items-baseline justify-between gap-3 px-5 pt-5">
        <h3 class="text-on-surface text-sm font-semibold">Live vitals</h3>
        <span class="text-on-surface-faint text-xs">heartbeat {heartbeatLabel} ago</span>
    </div>
    <div class="flex flex-col gap-5 px-5 pt-4 pb-5">
        <div>
            <div class="mb-1 flex items-baseline justify-between">
                <span
                    class="text-on-surface-faint font-mono text-[11px] font-medium tracking-[0.14em] uppercase"
                >
                    CPU · {stats.cpuCores} core{stats.cpuCores === 1 ? "" : "s"}
                </span>
                <span class="text-on-surface text-lg font-semibold">{cpuPct.toFixed(0)}%</span>
            </div>
            <Progress value={cpuPct} variant={barVariant(cpuPct)} />
        </div>

        <div>
            <div class="mb-1 flex items-baseline justify-between">
                <span
                    class="text-on-surface-faint font-mono text-[11px] font-medium tracking-[0.14em] uppercase"
                >
                    Memory · {formatBytes(stats.memUsed)} / {formatBytes(stats.memTotal)}
                </span>
                <span class="text-on-surface text-lg font-semibold">{memPct.toFixed(0)}%</span>
            </div>
            <Progress value={memPct} variant={barVariant(memPct)} />
        </div>

        <!-- -mb-2 trims the column's gap-5 so the rule sits 12px above the grid. -->
        <Separator class="-mb-2" />
        <div class="grid grid-cols-2 gap-3">
            <div>
                <div
                    class="text-on-surface-faint font-mono text-[11px] font-medium tracking-[0.14em] uppercase"
                >
                    Daemon uptime
                </div>
                <div class="text-on-surface mt-0.5 text-sm font-medium">{stats.uptime || "—"}</div>
            </div>
            <div>
                <div
                    class="text-on-surface-faint font-mono text-[11px] font-medium tracking-[0.14em] uppercase"
                >
                    Running now
                </div>
                <div class="text-on-surface mt-0.5 text-sm font-medium">
                    {runningNow}
                    <span class="text-on-surface-faint text-xs font-normal"
                        >run{runningNow === 1 ? "" : "s"}</span
                    >
                    {#if runningServices > 0}
                        <span class="text-on-surface-faint text-xs font-normal">·</span>
                        {runningServices}
                        <span class="text-on-surface-faint text-xs font-normal"
                            >service{runningServices === 1 ? "" : "s"}</span
                        >
                    {/if}
                </div>
            </div>
        </div>
        {#if settings}
            <Separator class="-mb-2" />
            {@render settings()}
        {/if}
    </div>
</Card>
