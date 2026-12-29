<!-- Every run as a dot, over the line of what is usual, so a drift or a spike shows. -->
<script lang="ts">
    import { formatRunTime } from "@runwisp/station-common";
    import UsagePlot from "@runwisp/ui/components/UsagePlot.svelte";
    import { nearestIndex } from "@runwisp/ui/utils/usage-series.js";
    import {
        ceilUse,
        formatUse,
        rollingMedian,
        runUse,
        type Metric,
        type UseRun,
    } from "./usage.js";

    let {
        runs,
        metric,
        from,
        to,
    }: {
        /** Newest first. */
        runs: UseRun[];
        metric: Metric;
        from: number;
        to: number;
    } = $props();

    const HEIGHT = 140;
    const WIDTH = 1000;

    const dots = $derived(
        runs
            .filter((r) => r.startedAt)
            .map((run) => ({ run, at: Date.parse(run.startedAt!), value: runUse(run.use, metric) }))
            .reverse(),
    );
    const usual = $derived(rollingMedian(dots.map((d) => d.value)));
    const peak = $derived(Math.max(0, ...dots.map((d) => d.value)));
    const top = $derived(ceilUse(peak, metric));
    const x = (at: number) => Math.min(1, Math.max(0, (at - from) / Math.max(1, to - from)));

    let hovered = $state<number>();
    const picked = $derived(hovered === undefined ? undefined : dots[hovered]);
    const latest = $derived(dots.at(-1));
    const read = $derived(picked ?? latest);
</script>

<div class="font-mono text-[11px] leading-4 text-on-surface-faint tabular-nums">
    <UsagePlot
        testid="usage-dots"
        label="Each run"
        value={read ? formatUse(read.value, metric) : ""}
        moment={read ? `#${read.run.number}, ${formatRunTime(read.at)}` : ""}
        live={false}
        peak={formatUse(peak, metric)}
        top={formatUse(top, metric)}
        {from}
        {to}
        height={HEIGHT}
        onpoint={(at) =>
            (hovered =
                at === undefined
                    ? undefined
                    : nearestIndex(
                          dots.map((d) => d.at),
                          at,
                      ))}
    >
        <svg
            viewBox="0 0 {WIDTH} {HEIGHT}"
            preserveAspectRatio="none"
            class="absolute inset-0 size-full"
            aria-hidden="true"
        >
            <polyline
                points={dots
                    .map(
                        (d, i) =>
                            `${(x(d.at) * WIDTH).toFixed(1)},${(HEIGHT * (1 - usual[i]! / top)).toFixed(1)}`,
                    )
                    .join(" ")}
                class="text-on-surface-muted"
                fill="none"
                stroke="currentColor"
                stroke-width="1.5"
                vector-effect="non-scaling-stroke"
            />
        </svg>
        {#each dots as d, i (d.run.id)}
            <!-- The table below is the keyboard's way to a run. -->
            <a
                href="/tasks/{d.run.taskId}/runs/{d.run.id}"
                tabindex="-1"
                aria-hidden="true"
                class="absolute -translate-x-1/2 -translate-y-1/2 p-1"
                style:left="{x(d.at) * 100}%"
                style:top="{(1 - d.value / top) * 100}%"
            >
                <span
                    class="block rounded-full bg-chart-1 ring-surface-raised {dots.length > 100
                        ? 'size-1.5'
                        : 'size-2 ring-1'} {hovered === i ? 'scale-150' : ''}"
                ></span>
            </a>
        {/each}
    </UsagePlot>
</div>
