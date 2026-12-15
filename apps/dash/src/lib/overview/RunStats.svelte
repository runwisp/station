<script lang="ts">
    import { formatDuration } from "@runwisp/ui/utils/format.js";
    import { Card, formatTimeHM, StatusDot } from "@runwisp/ui";

    import type { RunHour, RunSummary } from "#lib/api/overview.js";

    let {
        summary,
        serviceTotal,
        offlineCount,
        relShort,
    }: {
        summary: RunSummary;
        /** Running services, counted out of summary.active. */
        serviceTotal: number;
        offlineCount: number;
        /** Terse relative time; reads the page clock so it ticks. */
        relShort: (date: Date) => string;
    } = $props();

    // The day at a glance: a headline count over a quiet hourly bar chart,
    // and beside it a success ring next to the number it draws (the Runners
    // card below has the runners). Successes
    // are the calm teal, failures the one red thing. Pointing at an hour dims
    // the others and the headline and legend read that hour.
    type Counts = Pick<RunHour, "succeeded" | "failed" | "other">;
    const total = (c: Counts) => c.succeeded + c.failed + c.other;

    const hours = $derived(summary.hours);
    const day = $derived<Counts>(
        hours.reduce(
            (sum, h) => ({
                succeeded: sum.succeeded + h.succeeded,
                failed: sum.failed + h.failed,
                other: sum.other + h.other,
            }),
            { succeeded: 0, failed: 0, other: 0 },
        ),
    );
    // The smallest 1, 2 or 5 × 10ⁿ at or above the busiest hour.
    const scaleTop = $derived.by(() => {
        const peak = Math.max(0, ...hours.map(total));
        if (peak <= 1) return 1;
        const mag = 10 ** Math.floor(Math.log10(peak));
        return ([1, 2, 5, 10].find((m) => m * mag >= peak) ?? 10) * mag;
    });

    let hovered = $state<number | null>(null);
    const focus = $derived(hovered == null ? null : hours[hovered]);
    const shown = $derived<Counts>(focus ?? day);

    // Whole percent rounded down, so 99.6% never reads 100%.
    const finished = $derived(day.succeeded + day.failed);
    const successPct = $derived(finished > 0 ? Math.floor((100 * day.succeeded) / finished) : null);
    // A few failures in a busy day aren't an alarm: red only below half.
    const successTone = $derived(
        successPct == null || successPct >= 80
            ? "text-on-surface"
            : successPct < 50
              ? "text-danger-soft-text"
              : "text-warning-soft-text",
    );

    // Services always run and have their own card. active also counts
    // dispatched and stopping runs, so clamp rather than show a negative.
    const inProgress = $derived(Math.max(0, summary.active - serviceTotal));
    const blocked = $derived(summary.pending > 0 && offlineCount > 0);

    // A count opens the runs list filtered to it. The list's date filter is
    // whole UTC days, so the window reaches back to the start of its first day.
    // ponytail: failed links to status=err only (the count adds timeouts and
    // crashes); the list filters on one status.
    function runsHref(status: string, windowed: boolean): string {
        const from = windowed && hours[0] ? hours[0].start.toISOString().slice(0, 10) : "";
        return `/runs?status=${status}${from ? `&startedAtFrom=${from}` : ""}`;
    }

    type Part = { key: keyof Counts; label: string; color: string; status?: string };
    const SUCCEEDED: Part = {
        key: "succeeded",
        label: "succeeded",
        color: "text-chart-good",
        status: "ok",
    };
    const FAILED: Part = { key: "failed", label: "failed", color: "text-chart-bad", status: "err" };
    const OTHER: Part = { key: "other", label: "other", color: "text-chart-other" };
    const LEGEND = [SUCCEEDED, FAILED, OTHER];
    // Top to bottom: failures last, so they sit on the baseline.
    const STACK = [OTHER, SUCCEEDED, FAILED];

    function hourRange(start: Date): string {
        return `${formatTimeHM(start)}–${formatTimeHM(new Date(start.getTime() + 3_600_000))}`;
    }

    // Ring geometry in viewBox units: slices are dashes on one circle from
    // 12 o'clock, each as long as its share.
    const BOX = 48;
    const W = 5;
    const R = (BOX - W) / 2;
    const C = 2 * Math.PI * R;
    type Slice = { label: string; value: number; color: string };
    function dashes(slices: Slice[]) {
        const visible = slices.filter((s) => s.value > 0);
        const sum = visible.reduce((n, s) => n + s.value, 0);
        let offset = 0;
        return visible.map((s) => {
            const length = (s.value / sum) * C;
            const d = { ...s, length, offset };
            offset += length;
            return d;
        });
    }
</script>

<div class="lift relative rounded-[3px]">
    <Card padding="none">
        <div class="grid gap-6 p-5 md:grid-cols-[minmax(0,1fr)_auto] md:p-6">
            <div class="min-w-0">
                <!-- Headline: the day's count, or the hovered hour's. -->
                <div class="flex flex-wrap items-end justify-between gap-x-6 gap-y-2">
                    <div>
                        <p class="font-mono text-xs text-on-surface-muted tabular-nums">
                            {focus ? hourRange(focus.start) : "Last 24 hours"}
                        </p>
                        <p class="mt-1 flex items-baseline gap-1.5">
                            <span
                                class="font-mono text-3xl leading-none font-semibold tracking-tight text-on-surface tabular-nums"
                                >{total(shown)}</span
                            >
                            <span class="font-mono text-sm text-on-surface-muted"
                                >{total(shown) === 1 ? "run" : "runs"}</span
                            >
                        </p>
                    </div>
                    <ul
                        class="flex flex-wrap items-center gap-x-4 gap-y-1 pb-0.5 font-mono text-xs text-on-surface-muted tabular-nums"
                    >
                        {#each LEGEND as part (part.key)}
                            <!-- The day's counts link to their runs; an hour's don't. -->
                            <li>
                                <svelte:element
                                    this={part.status && !focus ? "a" : "span"}
                                    href={part.status && !focus
                                        ? runsHref(part.status, true)
                                        : undefined}
                                    class="flex items-center gap-1.5 {part.status && !focus
                                        ? 'hover:text-on-surface hover:underline'
                                        : ''}"
                                >
                                    <span class="size-2 rounded-full bg-current {part.color}"
                                    ></span>
                                    <span class="font-semibold text-on-surface"
                                        >{shown[part.key]}</span
                                    >
                                    {part.label}
                                </svelte:element>
                            </li>
                        {/each}
                    </ul>
                </div>

                <!-- Gridlines at half and at the scale's top, labelled on the right;
                 one bar per hour. -->
                <div class="mt-5 flex gap-2">
                    <div class="relative min-w-0 flex-1">
                        <div class="pointer-events-none absolute inset-x-0 top-0 h-24">
                            <div
                                class="absolute inset-x-0 top-0 border-t border-dashed border-outline"
                            ></div>
                            <div
                                class="absolute inset-x-0 top-1/2 border-t border-dashed border-outline"
                            ></div>
                        </div>
                        <div
                            class="relative grid h-24 grid-cols-[repeat(24,minmax(0,1fr))] border-b border-outline-hover"
                            role="img"
                            aria-label="Runs per hour over the last 24 hours: {day.succeeded} succeeded, {day.failed} failed, {day.other} other"
                            onpointerleave={() => (hovered = null)}
                        >
                            {#each hours as h, i (h.start.getTime())}
                                <!-- The whole column is the hover target, not just the bar. -->
                                <div
                                    class="flex h-full flex-col justify-end px-[17%] {hovered !=
                                        null && hovered !== i
                                        ? 'opacity-35'
                                        : ''}"
                                    onpointerenter={() => (hovered = i)}
                                    aria-hidden="true"
                                >
                                    {#if total(h) > 0}
                                        <div
                                            class="flex min-h-[3px] flex-col overflow-hidden rounded-t-[3px]"
                                            style:height="{(100 * total(h)) / scaleTop}%"
                                        >
                                            {#each STACK as part (part.key)}
                                                {#if h[part.key] > 0}
                                                    <span
                                                        class="min-h-[2px] basis-0 bg-current {part.color}"
                                                        style:flex-grow={h[part.key]}
                                                    ></span>
                                                {/if}
                                            {/each}
                                        </div>
                                    {/if}
                                </div>
                            {/each}
                            {#if total(day) === 0}
                                <p
                                    class="absolute inset-0 flex items-center justify-center text-xs text-on-surface-faint"
                                >
                                    No runs in the last 24 hours
                                </p>
                            {/if}
                        </div>
                        <!-- Hour marks every six hours; none close enough to "now"
                         to run into it. -->
                        <div
                            class="mt-1.5 grid grid-cols-[repeat(24,minmax(0,1fr))] font-mono text-2xs text-on-surface-faint tabular-nums"
                            aria-hidden="true"
                        >
                            {#each hours as h, i (h.start.getTime())}
                                <span class="whitespace-nowrap">
                                    {#if i === hours.length - 1}
                                        <span class="block text-right">now</span>
                                    {:else if h.start.getHours() % 6 === 0 && i < hours.length - 3}
                                        {formatTimeHM(h.start)}
                                    {/if}
                                </span>
                            {/each}
                        </div>
                    </div>
                    <div
                        class="relative h-24 w-6 shrink-0 font-mono text-2xs text-on-surface-faint tabular-nums"
                        aria-hidden="true"
                    >
                        <span class="absolute top-0 -translate-y-1/2">{scaleTop}</span>
                        {#if scaleTop > 1}
                            <span class="absolute top-1/2 -translate-y-1/2">{scaleTop / 2}</span>
                        {/if}
                        <span class="absolute bottom-0 translate-y-1/2">0</span>
                    </div>
                </div>

                {#if summary.lastFailureAt || summary.avgSuccessDurationMs != null}
                    <p
                        class="mt-4 flex flex-wrap gap-x-3 font-mono text-xs text-on-surface-faint tabular-nums"
                    >
                        {#if summary.lastFailureAt}
                            <span>last failure {relShort(summary.lastFailureAt)}</span>
                        {/if}
                        {#if summary.lastFailureAt && summary.avgSuccessDurationMs != null}
                            <span aria-hidden="true">·</span>
                        {/if}
                        {#if summary.avgSuccessDurationMs != null}
                            <span
                                >avg {formatDuration(summary.avgSuccessDurationMs)} per success</span
                            >
                        {/if}
                    </p>
                {/if}
            </div>

            <!-- Two rings, each beside the number it draws, and what is live
             right now under them. -->
            <div
                class="flex flex-col justify-center gap-5 border-t border-outline-faint pt-5 md:border-t-0 md:border-l md:pt-0 md:pl-6"
            >
                <div class="flex flex-row flex-wrap gap-x-8 gap-y-5 md:flex-col">
                    {@render ring(
                        [
                            { label: "succeeded", value: day.succeeded, color: SUCCEEDED.color },
                            { label: "failed", value: day.failed, color: FAILED.color },
                        ],
                        successPct == null ? "—" : String(successPct),
                        successPct == null ? "" : "%",
                        "runs succeeded",
                        successTone,
                    )}
                </div>
                <p
                    class="flex items-center gap-1.5 font-mono text-xs whitespace-nowrap text-on-surface-faint tabular-nums"
                >
                    {#if inProgress > 0}<StatusDot tone="primary" pulse />{/if}
                    <!-- All-time counts: no time window on these links. -->
                    <a
                        href={runsHref("running", false)}
                        class="hover:underline {inProgress > 0 ? 'text-on-surface' : ''}"
                        >{inProgress} running</a
                    >
                    <span aria-hidden="true">·</span>
                    <a
                        href={runsHref("pending", false)}
                        class="hover:underline {blocked ? 'text-danger-soft-text' : ''}"
                        title={blocked ? "Waiting for an offline runner" : undefined}
                        >{summary.pending} queued</a
                    >
                </p>
            </div>
        </div>
    </Card>
</div>

{#snippet ring(slices: Slice[], value: string, unit: string, label: string, tone: string)}
    <figure class="flex items-center gap-3">
        <svg viewBox="0 0 {BOX} {BOX}" class="size-11 shrink-0 -rotate-90" aria-hidden="true">
            <circle
                cx={BOX / 2}
                cy={BOX / 2}
                r={R}
                fill="none"
                stroke-width={W}
                class="stroke-outline-faint"
            />
            {#each dashes(slices) as d (d.label)}
                <circle
                    cx={BOX / 2}
                    cy={BOX / 2}
                    r={R}
                    fill="none"
                    stroke="currentColor"
                    stroke-width={W}
                    stroke-dasharray="{d.length} {C}"
                    stroke-dashoffset={-d.offset}
                    class={d.color}
                >
                    <title>{d.value} {d.label}</title>
                </circle>
            {/each}
        </svg>
        <figcaption class="min-w-0">
            <span
                class="block font-mono text-xl leading-tight font-semibold tracking-tight tabular-nums {tone}"
                >{value}<span class="text-sm font-medium text-on-surface-faint">{unit}</span></span
            >
            <span class="block font-mono text-xs whitespace-nowrap text-on-surface-muted"
                >{label}</span
            >
        </figcaption>
    </figure>
{/snippet}
