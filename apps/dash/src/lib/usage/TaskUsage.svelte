<!-- What one task uses, on each of the runners picked: in total, and run by run. -->
<script lang="ts">
    import { Card, EmptyState, ErrorState } from "@runwisp/ui";
    import {
        cells,
        change,
        formatChange,
        formatUse,
        METRICS,
        RANGES,
        sum,
        totalOf,
        type Metric,
    } from "./usage.js";
    import { loadRuns, loadUsage, usageView, type UsageFilter } from "./usage-data.svelte.js";
    import UsageBars from "./UsageBars.svelte";
    import UsageControls from "./UsageControls.svelte";
    import UsageDots from "./UsageDots.svelte";
    import UsageRuns from "./UsageRuns.svelte";

    let {
        orgId,
        copies,
        service,
    }: { orgId: string; copies: { id: string; runnerId: string }[]; service: boolean } = $props();

    const filter = $derived<UsageFilter>({ orgId, taskIds: copies.map((c) => c.id) });
    const data = loadUsage(() => filter);
    // For the dots, or a service's restarts.
    const latest = loadRuns(() => ({ ...filter, sort: "latest", limit: 200 }));
    const usage = $derived(data.value);
    const metric = $derived(usageView.metric);
    const range = $derived(RANGES.find((r) => r.value === usageView.hours)!);

    const lines = $derived(usage?.tasks ?? []);
    const add = (values: number[], m: Metric) =>
        m === "peak" ? Math.max(0, ...values) : sum(values);
    const total = $derived(
        add(
            lines.map((l) => totalOf(l.total, metric)),
            metric,
        ),
    );
    const runs = $derived(sum(lines.map((l) => l.total.runs)));
    const before = $derived(
        lines.length > 0 && lines.every((l) => l.previous)
            ? lines.map((l) => l.previous!)
            : undefined,
    );
    const totalBefore = $derived(
        before &&
            add(
                before.map((p) => totalOf(p, metric)),
                metric,
            ),
    );
    const runsBefore = $derived(before && sum(before.map((p) => p.runs)));

    // Whether it grew, and why: more runs, or heavier ones.
    const stats = $derived([
        {
            label: metric === "peak" ? "highest" : "in total",
            value: formatUse(total, metric),
            change: change(total, totalBefore),
        },
        ...(service || runs === 0
            ? []
            : [
                  {
                      label: "runs",
                      value: runs.toLocaleString("en"),
                      change: change(runs, runsBefore),
                  },
                  ...(metric === "peak"
                      ? []
                      : [
                            {
                                label: "per run",
                                value: formatUse(total / runs, metric),
                                change: change(
                                    total / runs,
                                    runsBefore ? totalBefore! / runsBefore : undefined,
                                ),
                            },
                        ]),
              ]),
    ]);

    const COLORS = [
        "text-chart-1",
        "text-chart-2",
        "text-chart-3",
        "text-chart-4",
        "text-chart-5",
        "text-chart-6",
    ];
    // ponytail: past six runners they share a grey; the totals stay right.
    const series = $derived(
        lines.map((l) => ({
            key: l.key,
            label: l.runnerId ?? l.name,
            color: COLORS[copies.findIndex((c) => c.id === l.taskId)] ?? "text-chart-other",
            values: cells(l, metric),
            total: totalOf(l.total, metric),
        })),
    );
    const from = $derived(usage?.edges[0] ?? 0);
    const dots = $derived(latest.value?.runs ?? []);
    const dotsFrom = $derived(
        dots.length === 200
            ? Math.max(from, Date.parse(dots.at(-1)?.startedAt ?? "") || from)
            : from,
    );
    const restarts = $derived(
        service ? dots.map((r) => Date.parse(r.finishedAt ?? "")).filter((t) => t >= from) : [],
    );
    const metricLabel = $derived(METRICS.find((m) => m.value === metric)!.label);
</script>

<div class="space-y-4">
    <Card padding="lg">
        <UsageControls />
        {#if !usage}
            {#if data.error}
                <ErrorState
                    title="Couldn't load the resource use"
                    message={data.error}
                    onRetry={data.load}
                />
            {:else}
                <p class="min-h-72 text-xs text-on-surface-faint">Loading…</p>
            {/if}
        {:else if total === 0}
            <EmptyState
                title={usage.needsUpgrade
                    ? "Update runwisp on the runner"
                    : "Nothing measured in this time"}
                description={usage.needsUpgrade
                    ? "Its version can't report what tasks use."
                    : undefined}
            />
        {:else}
            <dl class="mb-6 flex flex-wrap gap-x-10 gap-y-3">
                {#each stats as s (s.label)}
                    <div class="flex flex-col-reverse">
                        <dt class="text-xs text-on-surface-muted">
                            {s.label}
                            {#if s.change !== undefined && Math.abs(s.change) >= 0.05}
                                <span
                                    class={s.change >= 0.2 ? "font-semibold text-on-surface" : ""}
                                    title="vs the {range.before} before"
                                    >{formatChange(s.change)}</span
                                >
                            {/if}
                        </dt>
                        <dd class="m-0 font-mono text-xl font-semibold text-on-surface">
                            {s.value}
                        </dd>
                    </div>
                {/each}
            </dl>
            <div class="space-y-8">
                {#if !service && dots.length > 1}
                    <UsageDots runs={dots} {metric} from={dotsFrom} to={usage.until} />
                {/if}
                <UsageBars
                    label={metricLabel}
                    {total}
                    {metric}
                    edges={usage.edges}
                    until={usage.until}
                    {series}
                    marks={restarts}
                />
            </div>
        {/if}
    </Card>
    {#if !service && total > 0}
        <Card padding="none">
            <UsageRuns {filter} named={copies.length > 1} />
        </Card>
    {/if}
</div>
