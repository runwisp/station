<!--
  One metric over time. CPU and RAM time stack, a bar per cell; peaks don't add
  up, so those are a line each. The legend reads the cell pointed at, else the
  whole time.
-->
<script module lang="ts">
    export interface Series {
        key: string;
        label: string;
        /** Tailwind text colour; the marks draw in currentColor. */
        color: string;
        values: number[];
        total: number;
    }
</script>

<script lang="ts">
    import UsagePlot from "@runwisp/ui/components/UsagePlot.svelte";
    import { formatRunDay, formatTimeHM } from "@runwisp/ui/utils/format.js";
    import { ceilUse, formatUse, type Metric } from "./usage.js";

    let {
        label,
        total,
        note = "",
        metric,
        edges,
        until,
        series,
        machine,
        marks = [],
    }: {
        label: string;
        /** The headline, when no cell is pointed at, and what follows it. */
        total: number;
        note?: string;
        metric: Metric;
        edges: number[];
        until: number;
        /** Bottom up. */
        series: Series[];
        /** The whole server, a line the viewer can turn on. */
        machine?: { label: string; values: number[]; total: number };
        /** Moments to mark, Unix ms: a service's restarts. */
        marks?: number[];
    } = $props();

    const WIDTH = 1000;
    const HEIGHT = 180;

    let hovered = $state<number>();
    let showMachine = $state(false);
    let plotWidth = $state(0);

    const n = $derived(edges.length - 1);
    const from = $derived(edges[0] ?? 0);
    const span = $derived(Math.max(1, until - from));
    const stacked = $derived(metric !== "peak");
    const lines = $derived(machine && showMachine ? [machine.values] : []);
    const at = (values: readonly number[], i: number) => values[i] ?? 0;
    // Each cell's height: the stack, or the highest of the peaks.
    const heights = $derived(
        Array.from({ length: n }, (_, i) => {
            const all = series.map((s) => at(s.values, i));
            return stacked ? all.reduce((a, b) => a + b, 0) : Math.max(0, ...all);
        }),
    );
    const peak = $derived(Math.max(0, ...heights));
    const top = $derived(ceilUse(Math.max(peak, ...lines.flat()), metric));
    const picked = $derived(hovered !== undefined && hovered < n ? hovered : undefined);

    const x = (time: number) => (Math.min(1, Math.max(0, (time - from) / span)) * WIDTH).toFixed(1);
    const y = (value: number) => HEIGHT * (1 - value / top);
    const middle = (i: number) => x((at(edges, i) + Math.min(until, edges[i + 1] ?? until)) / 2);
    // A pixel between bars, in viewBox units; none once they're too thin for it.
    const gap = $derived(plotWidth / Math.max(1, n) > 4 ? WIDTH / Math.max(1, plotWidth) : 0);

    // Every series' bars as one path, each on top of the ones below it.
    const bars = $derived.by(() => {
        if (!stacked) return [];
        const base = Array.from({ length: n }, () => 0);
        return series.map((s) => {
            let d = "";
            for (let i = 0; i < n; i++) {
                const value = at(s.values, i);
                if (value <= 0) continue;
                const low = base[i]!;
                base[i] = low + value;
                const right = Math.min(until, edges[i + 1]!);
                const w = Math.max(Number(x(right)) - Number(x(edges[i]!)) - gap, 0.5);
                d += `M${x(edges[i]!)},${y(low).toFixed(1)}h${w.toFixed(1)}V${y(low + value).toFixed(1)}h-${w.toFixed(1)}Z`;
            }
            return d;
        });
    });

    /** A line through the cells something ran in, broken where nothing did. */
    function line(values: readonly number[]): string {
        let d = "";
        for (let i = 0; i < n; i++) {
            const value = at(values, i);
            if (value <= 0) continue;
            const p = `${middle(i)},${y(value).toFixed(1)}`;
            const joined = i > 0 && at(values, i - 1) > 0;
            // Alone it's a line of no length, whose round caps draw a dot.
            d += joined ? `L${p}` : `M${p}L${p}`;
        }
        return d;
    }

    function pointAt(time: number | undefined) {
        const i = time === undefined ? -1 : edges.findIndex((e) => e > time) - 1;
        hovered = i >= 0 ? i : undefined;
    }

    function when(i: number): string {
        const start = new Date(edges[i]!);
        const end = new Date(edges[i + 1]!);
        const length = edges[i + 1]! - edges[i]!;
        const DAY = 86_400_000;
        if (length > 2 * DAY)
            return `${formatRunDay(start)} to ${formatRunDay(new Date(end.getTime() - 1))}`;
        if (length > DAY / 2) return formatRunDay(start);
        const clock = `${formatTimeHM(start)} to ${formatTimeHM(end)}`;
        return span > DAY / 2 ? `${formatRunDay(start)}, ${clock}` : clock;
    }

    // A server that uses nothing at all wasn't reporting.
    const unmeasured = $derived(
        picked !== undefined && machine !== undefined && at(machine.values, picked) === 0,
    );
    const read = (s: { values: number[]; total: number }) =>
        unmeasured ? "-" : formatUse(picked === undefined ? s.total : at(s.values, picked), metric);
    const shown = $derived(
        unmeasured
            ? "not measured"
            : formatUse(picked === undefined ? total : heights[picked]!, metric),
    );
</script>

{#snippet swatch(color: string, dashed = false)}
    <svg class="size-2.5 shrink-0 {color}" viewBox="0 0 10 10" aria-hidden="true">
        {#if dashed}
            <path d="M0,5H4M6,5H10" stroke="currentColor" stroke-width="2" />
        {:else}
            <rect width="10" height="10" rx="1.5" fill="currentColor" />
        {/if}
    </svg>
{/snippet}

<div class="group/usage font-mono text-[11px] leading-4 text-on-surface-faint tabular-nums">
    <UsagePlot
        testid="usage-bars"
        {label}
        value={shown}
        moment={picked === undefined ? note : when(picked)}
        live={false}
        peak={formatUse(peak, metric)}
        top={formatUse(top, metric)}
        {from}
        to={until}
        height={HEIGHT}
        bind:width={plotWidth}
        onpoint={pointAt}
    >
        <svg
            viewBox="0 0 {WIDTH} {HEIGHT}"
            preserveAspectRatio="none"
            class="absolute inset-0 size-full"
            aria-hidden="true"
        >
            {#each series as s, i (s.key)}
                {#if stacked}
                    <path d={bars[i]} class={s.color} fill="currentColor" />
                {:else}
                    <path
                        d={line(s.values)}
                        class={s.color}
                        fill="none"
                        stroke="currentColor"
                        stroke-width={2}
                        stroke-linejoin="round"
                        stroke-linecap="round"
                        vector-effect="non-scaling-stroke"
                    />
                {/if}
            {/each}
            {#each lines as values, i (i)}
                <path
                    d={line(values)}
                    class="text-on-surface-muted"
                    fill="none"
                    stroke="currentColor"
                    stroke-width="1.5"
                    stroke-dasharray="6 4"
                    vector-effect="non-scaling-stroke"
                />
            {/each}
        </svg>
        {#each marks as mark (mark)}
            <div
                class="pointer-events-none absolute inset-y-0 border-l border-dotted border-on-surface-muted"
                style:left="{((mark - from) / span) * 100}%"
            ></div>
        {/each}
        {#if picked !== undefined}
            <div
                class="pointer-events-none absolute inset-y-0 border-l border-on-surface-muted"
                style:left="{(Number(middle(picked)) / WIDTH) * 100}%"
            ></div>
        {/if}
    </UsagePlot>
    <input
        type="range"
        class="sr-only"
        aria-label="Moment in the history"
        aria-valuetext={picked === undefined
            ? `${label} ${shown}`
            : [when(picked), ...series.map((s) => `${s.label} ${read(s)}`)].join(", ")}
        min="0"
        max={Math.max(0, n - 1)}
        bind:value={() => picked ?? n - 1, (i) => (hovered = i)}
        onfocus={() => (hovered = n - 1)}
        onblur={() => (hovered = undefined)}
    />
    {#if series.length > 1 || machine}
        <ul class="mt-3 flex flex-wrap gap-x-5 gap-y-1.5 text-xs">
            {#each series as s (s.key)}
                <li class="flex min-w-0 items-center gap-1.5">
                    {@render swatch(s.color)}
                    <span class="max-w-56 truncate text-on-surface-muted" title={s.label}
                        >{s.label}</span
                    >
                    <span class="text-on-surface">{read(s)}</span>
                </li>
            {/each}
            {#if machine}
                <li>
                    <button
                        type="button"
                        aria-pressed={showMachine}
                        onclick={() => (showMachine = !showMachine)}
                        class="flex cursor-pointer items-center gap-1.5 hover:text-primary {showMachine
                            ? ''
                            : 'opacity-60'}"
                    >
                        {@render swatch("text-on-surface-muted", true)}
                        <span class="text-on-surface-muted">{machine.label}</span>
                        <span class="text-on-surface">{read(machine)}</span>
                    </button>
                </li>
            {/if}
            {#if marks.length > 0}
                <li class="flex items-center gap-1.5">
                    <span class="h-2.5 border-l border-dotted border-on-surface-muted"></span>
                    <span class="text-on-surface-muted">Restarts</span>
                    <span class="text-on-surface">{marks.length}</span>
                </li>
            {/if}
        </ul>
    {/if}
</div>
