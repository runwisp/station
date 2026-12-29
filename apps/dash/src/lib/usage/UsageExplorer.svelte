<!--
  What uses the CPU and memory of one runner, or of all of them: one metric at a
  time drives the chart, the ranking and the runs.
-->
<script lang="ts">
    import { Infinity as InfinityIcon } from "@lucide/svelte";
    import { TaskRef } from "@runwisp/station-ui";
    import {
        Card,
        ChoiceGroup,
        DataGrid,
        EmptyState,
        ErrorState,
        Sparkline,
        type Column,
    } from "@runwisp/ui";
    import { TaskColorSlots } from "@runwisp/ui/utils/usage-stack.js";
    import {
        capacity,
        cells,
        change,
        formatChange,
        formatShare,
        formatUse,
        METRICS,
        RANGES,
        sum,
        totalOf,
        wholeCells,
        type Metric,
        type UseLine,
        type UseRunner,
    } from "./usage.js";
    import { loadUsage, usageView, type UsageFilter } from "./usage-data.svelte.js";
    import UsageBars, { type Series } from "./UsageBars.svelte";
    import UsageControls from "./UsageControls.svelte";
    import UsageRuns from "./UsageRuns.svelte";

    let { orgId, runnerId }: { orgId: string; runnerId?: string } = $props();

    const filter = $derived<UsageFilter>({ orgId, runnerId });
    const data = loadUsage(() => filter);
    const usage = $derived(data.value);
    const metric = $derived(usageView.metric);

    type View = "tasks" | "runners" | "runs";
    let view = $state<View>("tasks");
    const byRunner = $derived(view === "runners");
    const views = $derived([
        { label: "Tasks & services", value: "tasks" as View },
        // Several to compare, and the viewer may see them.
        ...(usage && usage.runners.length > 1
            ? [{ label: "Runners", value: "runners" as View }]
            : []),
        { label: "Runs", value: "runs" as View },
    ]);

    interface Row {
        key: string;
        line: UseLine;
        label: string;
        href?: string;
        total: number;
        change?: number;
        share: number;
        cpu: number;
        memory: number;
        peak: number;
        runs: number;
        perRun?: number;
    }

    const lines = $derived<UseLine[]>((byRunner ? usage?.runners : usage?.tasks) ?? []);
    // What the lines add up to; peaks don't, so theirs is the highest.
    const total = $derived.by(() => {
        const all = lines.map((l) => totalOf(l.total, metric));
        return metric === "peak" ? Math.max(0, ...all) : sum(all);
    });

    const labelOf = (l: UseLine) =>
        l.kind === "runwisp"
            ? "RunWisp"
            : l.kind === "other"
              ? "Other tasks"
              : l.kind === "runner"
                ? l.runnerId || l.name
                : runnerId || !l.runnerId
                  ? l.name
                  : `${l.runnerId}/${l.name}`;

    const rows = $derived(
        lines.map((line): Row => {
            const t = totalOf(line.total, metric);
            const runs = line.total.runs;
            return {
                key: line.key,
                line,
                label: labelOf(line),
                href:
                    line.kind === "runner"
                        ? `/runners/${line.runnerId}?tab=resources`
                        : line.taskId
                          ? `/tasks/${line.taskId}?tab=resources`
                          : undefined,
                total: t,
                change: change(t, line.previous && totalOf(line.previous, metric)),
                share: t,
                cpu: line.total.cpuMs,
                memory: line.total.memoryKibSeconds,
                peak: line.total.peakMemoryKib,
                runs,
                perRun: metric !== "peak" && runs > 0 ? t / runs : undefined,
            };
        }),
    );

    // Ranked by the metric until another column is picked.
    let sortBy = $state<{ key: string; dir: "asc" | "desc" }>();
    const sort = $derived(sortBy ?? { key: metric as string, dir: "desc" as const });
    function handleSort(key: string) {
        const picked = METRICS.find((m) => m.value === key);
        if (picked && picked.value !== metric) {
            usageView.metric = picked.value;
            sortBy = undefined;
        } else {
            const first = key === "label" ? "asc" : "desc";
            const other = first === "asc" ? "desc" : "asc";
            sortBy = { key, dir: sort.key === key && sort.dir === first ? other : first };
        }
    }
    const sorted = $derived.by(() => {
        const value = (r: Row) => r[sort.key as "cpu"] as number | string | undefined;
        const flip = sort.dir === "desc" ? -1 : 1;
        return rows.toSorted((a, b) => {
            const [x, y] = [value(a), value(b)];
            // Unknown goes last either way.
            if (x === undefined || y === undefined)
                return Number(x === undefined) - Number(y === undefined);
            return flip * (typeof x === "string" ? x.localeCompare(String(y)) : x - Number(y));
        });
    });

    // The chart shows the biggest few by name and the rest as one. A task keeps
    // its colour as the metric, the range and the ranking change.
    const NAMED = 5;
    const slots = new TaskColorSlots();
    const series = $derived.by((): Series[] => {
        const named = rows
            .filter((r) => r.total > 0 && (r.href || r.line.kind === ""))
            .sort((a, b) => b.total - a.total)
            .slice(0, NAMED);
        const colors = slots.resolve(named.map((r) => r.key));
        const out = named.map((r) => ({
            key: r.key,
            label: r.label,
            color: colors.get(r.key) ?? "text-chart-other",
            values: cells(r.line, metric),
            total: r.total,
        }));
        const rest = rows.filter((r) => r.total > 0 && !named.includes(r));
        if (metric === "peak" || rest.length === 0) return out;
        const values = (usage?.edges ?? [])
            .slice(1)
            .map((_, i) => sum(rest.map((r) => cells(r.line, metric)[i] ?? 0)));
        const label = byRunner
            ? "Other runners"
            : rest.length === 1
              ? rest[0]!.label
              : "Everything else";
        return [
            ...out,
            { key: "rest", label, color: "text-chart-other", values, total: sum(values) },
        ];
    });

    const machine = $derived(
        usage?.machine && !byRunner
            ? {
                  label: runnerId ? "Whole server" : "All servers",
                  values: cells(usage.machine, metric),
                  total: totalOf(usage.machine.total, metric),
              }
            : undefined,
    );

    const range = $derived(RANGES.find((r) => r.value === usageView.hours)!);
    // "7% of the server, ▲ 17% vs the 30 days before"
    const note = $derived.by(() => {
        const top = rows.length ? rows.reduce((a, b) => (b.total > a.total ? b : a)) : undefined;
        if (metric === "peak") return top?.total ? `by ${top.label}` : "";
        const whole = usage?.machine ? capacity(usage.machine, metric) : 0;
        const before = lines.every((l) => l.previous)
            ? sum(lines.map((l) => totalOf(l.previous!, metric)))
            : undefined;
        const moved = change(total, before);
        return [
            whole > 0 &&
                `${formatShare(total, whole)} of ${runnerId ? "the server" : "all servers"}`,
            moved !== undefined &&
                `${formatChange(moved)} ${Math.abs(moved) < 0.05 ? "as" : "vs"} the ${range.before} before`,
        ]
            .filter(Boolean)
            .join(", ");
    });
    const metricLabel = $derived(METRICS.find((m) => m.value === metric)!.label);

    const num = (key: string, label: string, render: Column<Row>["render"]): Column<Row> => ({
        key,
        label,
        align: "right",
        sortable: true,
        render,
    });
    const columns = $derived<Column<Row>[]>([
        {
            key: "label",
            label: byRunner ? "Runner" : "Task",
            sortable: true,
            render: name,
        },
        { key: "trend", label: "Trend", align: "right", render: trend },
        num("change", "Change", changed),
        num("cpu", "CPU time", cpu),
        num("memory", "RAM time", memory),
        num("peak", "Peak RAM", peak),
        ...(metric === "peak"
            ? []
            : byRunner
              ? [{ ...num("used", "In use", used), sortable: false }]
              : [num("share", "Share", share)]),
        ...(byRunner ? [] : [num("runs", "Runs", runs)]),
        ...(byRunner || metric === "peak" ? [] : [num("perRun", "Per run", perRun)]),
    ]);

    // The cell that isn't over would read as a drop.
    const done = $derived(usage ? wholeCells(usage) : 0);
</script>

{#snippet name(r: Row)}
    <span class="flex w-max max-w-80 items-baseline gap-2 font-mono text-on-surface">
        {#if r.href}
            <a href={r.href} class="min-w-0 truncate hover:text-primary">
                {#if !runnerId && r.line.kind !== "runner" && r.line.runnerId}
                    <TaskRef runnerId={r.line.runnerId} name={r.line.name} />
                {:else}
                    {r.label}
                {/if}
            </a>
        {:else}
            <span class="truncate text-on-surface-muted">{r.label}</span>
        {/if}
        {#if r.line.kind === "service"}
            <InfinityIcon size={14} class="shrink-0 self-center" aria-label="Service" />
        {/if}
    </span>
{/snippet}
{#snippet trend(r: Row)}
    {@const values = cells(r.line, metric).slice(0, done)}
    <div class="ml-auto w-18 py-1 text-on-surface-muted">
        <Sparkline data={values} max={Math.max(1, ...values)} height={22} fillOpacity={0.1} />
    </div>
{/snippet}
{#snippet changed(r: Row)}
    <span
        class="font-mono whitespace-nowrap {(r.change ?? 0) >= 0.2
            ? 'font-semibold text-on-surface'
            : ''}">{formatChange(r.change)}</span
    >
{/snippet}
{#snippet figure(value: number, m: Metric)}
    <span class="font-mono whitespace-nowrap {m === metric ? 'text-on-surface' : ''}"
        >{formatUse(value, m)}</span
    >
{/snippet}
{#snippet cpu(r: Row)}{@render figure(r.cpu, "cpu")}{/snippet}
{#snippet memory(r: Row)}{@render figure(r.memory, "memory")}{/snippet}
{#snippet peak(r: Row)}{@render figure(r.peak, "peak")}{/snippet}
{#snippet share(r: Row)}
    <span class="font-mono">{formatShare(r.total, total)}</span>
{/snippet}
{#snippet used(r: Row)}
    <span class="font-mono">{formatShare(r.total, capacity(r.line as UseRunner, metric))}</span>
{/snippet}
{#snippet runs(r: Row)}
    <span class="font-mono">{r.runs > 0 ? r.runs.toLocaleString("en") : "-"}</span>
{/snippet}
{#snippet perRun(r: Row)}
    <span class="font-mono whitespace-nowrap"
        >{r.perRun === undefined ? "-" : formatUse(r.perRun, metric)}</span
    >
{/snippet}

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
        {:else if rows.length === 0}
            <EmptyState
                title={usage.needsUpgrade
                    ? "Update runwisp on this runner"
                    : "Nothing measured yet"}
                description={usage.needsUpgrade
                    ? "Its version can't report what tasks use."
                    : undefined}
            />
        {:else}
            <UsageBars
                label={metricLabel}
                {total}
                {note}
                {metric}
                edges={usage.edges}
                until={usage.until}
                {series}
                {machine}
            />
        {/if}
    </Card>

    {#if rows.length > 0}
        <Card padding="none">
            <div class="border-b border-outline-faint px-2 py-2">
                <ChoiceGroup
                    label="Ranking"
                    options={views}
                    value={view}
                    onselect={(v) => {
                        view = v;
                        sortBy = undefined;
                    }}
                />
            </div>
            {#if view === "runs"}
                <UsageRuns {filter} />
            {:else}
                <DataGrid
                    {columns}
                    data={sorted}
                    rowKey="key"
                    compact
                    bare
                    paginate
                    pageSize={25}
                    sortKey={sort.key}
                    sortDirection={sort.dir}
                    onSort={handleSort}
                />
            {/if}
        </Card>
    {/if}
</div>
