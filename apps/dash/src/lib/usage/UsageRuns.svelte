<!-- The runs that used the most of the picked metric, next to what is usual for their task. -->
<script lang="ts">
    import { formatRunTime } from "@runwisp/station-common";
    import { TaskRef } from "@runwisp/station-ui";
    import { Button, DataGrid, ErrorState, formatDuration, type Column } from "@runwisp/ui";
    import { formatUse, METRICS, runUse, type Metric, type UseRun } from "./usage.js";
    import { loadRuns, usageView, type UsageFilter } from "./usage-data.svelte.js";

    let { filter, named = true }: { filter: UsageFilter; named?: boolean } = $props();

    let limit = $state(25);
    const metric = $derived(usageView.metric);
    const list = loadRuns(() => ({ ...filter, sort: metric, limit }));
    const runs = $derived(list.value?.runs ?? []);

    const times = (r: UseRun) => {
        const usual = runUse(r.usual, metric);
        return usual > 0 ? runUse(r.use, metric) / usual : undefined;
    };
    const took = (r: UseRun) =>
        r.startedAt && r.finishedAt
            ? formatDuration(Date.parse(r.finishedAt) - Date.parse(r.startedAt))
            : "-";

    const columns: Column<UseRun>[] = [
        { key: "id", label: "Run", render: name },
        { key: "startedAt", label: "Started", align: "right", render: started },
        { key: "took", label: "Took", align: "right", render: duration },
        { key: "cpu", label: "CPU time", align: "right", sortable: true, render: cpu },
        { key: "memory", label: "RAM time", align: "right", sortable: true, render: memory },
        { key: "peak", label: "Peak RAM", align: "right", sortable: true, render: peak },
        { key: "usual", label: "Vs usual", align: "right", render: usual },
    ];
</script>

{#snippet name(r: UseRun)}
    <a
        href="/tasks/{r.taskId}/runs/{r.id}"
        class="flex min-w-0 items-baseline gap-1.5 font-mono text-on-surface hover:text-primary"
    >
        {#if named}
            {#if filter.runnerId}
                <span class="truncate">{r.taskName}</span>
            {:else}
                <TaskRef runnerId={r.runnerId} name={r.taskName} />
            {/if}
        {/if}
        <span class={named ? "text-on-surface-muted" : ""}>#{r.number}</span>
    </a>
{/snippet}
{#snippet started(r: UseRun)}
    <span class="font-mono whitespace-nowrap">{r.startedAt ? formatRunTime(r.startedAt) : "-"}</span
    >
{/snippet}
{#snippet duration(r: UseRun)}
    <span class="font-mono whitespace-nowrap">{took(r)}</span>
{/snippet}
{#snippet figure(r: UseRun, m: Metric)}
    <span class="font-mono whitespace-nowrap {m === metric ? 'text-on-surface' : ''}">
        {runUse(r.use, m) > 0 ? formatUse(runUse(r.use, m), m) : "-"}
    </span>
{/snippet}
{#snippet cpu(r: UseRun)}{@render figure(r, "cpu")}{/snippet}
{#snippet memory(r: UseRun)}{@render figure(r, "memory")}{/snippet}
{#snippet peak(r: UseRun)}{@render figure(r, "peak")}{/snippet}
{#snippet usual(r: UseRun)}
    {@const t = times(r)}
    <span class="font-mono whitespace-nowrap {t && t >= 2 ? 'font-semibold text-on-surface' : ''}">
        {t === undefined ? "-" : `${t >= 10 ? Math.round(t) : Math.round(t * 10) / 10}×`}
    </span>
{/snippet}

{#if list.error && !list.value}
    <ErrorState title="Couldn't load the runs" message={list.error} onRetry={list.load} />
{:else}
    <DataGrid
        {columns}
        data={runs}
        rowKey="id"
        compact
        bare
        sortKey={metric}
        sortDirection="desc"
        onSort={(key) => (usageView.metric = METRICS.find((m) => m.value === key)!.value)}
        emptyMessage={list.value ? "No measured runs in this time." : "Loading…"}
        {footer}
    />
{/if}

{#snippet footer()}
    {#if list.value?.from}
        <p class="mb-2 text-xs text-on-surface-muted">
            Only runs since {formatRunTime(list.value.from)} are ranked, there are too many before.
        </p>
    {/if}
    {#if runs.length === limit && limit < 200}
        <Button variant="ghost" size="sm" onclick={() => (limit = 200)}>Show more</Button>
    {/if}
{/snippet}
