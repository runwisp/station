<script lang="ts">
    import { savedPageSize } from "../../utils/page-size.js";
    import { untrack } from "svelte";
    import { Button, EmptyState, formatAge, TickingNow } from "@runwisp/ui";
    import {
        DataGrid,
        FilterBar,
        type FilterField,
        type FilterValues,
        isBlank,
        seedValues,
    } from "@runwisp/ui";
    import type { SelectOption } from "@runwisp/ui/components/Select.svelte";
    import TaskRef from "./TaskRef.svelte";
    import RunBulkBar from "./RunBulkBar.svelte";
    import CrudToolbar from "../crud/CrudToolbar.svelte";
    import SearchSelect from "../crud/SearchSelect.svelte";
    import CursorPager, { pagerVisible } from "../crud/CursorPager.svelte";
    import type { CursorPages } from "../../utils/cursor-pages.svelte.js";
    import type { TaskRun, RunQuery, RunBulkOp } from "./types.js";
    import { formatDuration, formatFullDateTime } from "@runwisp/ui/utils/format.js";
    import { RUN_STATUS, TRIGGER_DISPLAY, triggerLabel } from "./status-display.js";
    import { STATION_RUN_STATUSES, formatRunTime, runNumber } from "@runwisp/station-common";

    interface Props {
        runs?: TaskRun[];
        /** Where the host stands in the paged list; it loads the page on screen. */
        pages: CursorPages;
        loading?: boolean;
        // Seeds the filter/sort/page from the host's initial (URL) query.
        initialQuery?: RunQuery;
        onQueryChange?: (query: RunQuery) => void;
        onRowClick?: (run: TaskRun) => void;
        // Bulk run ops are enabled only when onBulk is provided (task detail).
        // It performs the op server-side and refetches; resolves so the bar can
        // clear its selection. The runner-detail view omits it.
        onBulk?: (op: RunBulkOp, ids: string[]) => Promise<void>;
        /** The bulk ops the viewer may run (each needs its own permission); all by default. */
        bulkOps?: RunBulkOp[];
        /**
         * A service's runs: the daemon restarts its instances, so Rerun (never
         * allowed for a service) and Stop (the instance comes straight back)
         * are left out of the bulk bar.
         */
        service?: boolean;
        // Org-wide mode (the Runs page): adds the Task column and task/runner
        // filters, each a picker that searches on the station (option values
        // are ids).
        scope?: {
            searchTasks: (query: string) => Promise<SelectOption[]>;
            searchRunners: (query: string) => Promise<SelectOption[]>;
        };
        // The Task column without the org-wide filters, for a list that
        // spans tasks but is already scoped (a runner's runs): it names the
        // task alone, since every row shares the runner.
        showTask?: boolean;
        // A Runner column, for one task's runs across its runners.
        showRunner?: boolean;
        // Next-step hint under "No runs yet" (unfiltered, not trash).
        emptyHint?: string;
        // Where the run page's breadcrumb leads back to (?from=), when the
        // list isn't on the task page itself.
        from?: "runs" | "runner";
    }

    let {
        runs = [],
        pages,
        loading = false,
        initialQuery,
        onQueryChange,
        onRowClick,
        onBulk,
        bulkOps = ["rerun", "cancel", "delete", "restore"],
        service = false,
        scope,
        showTask = false,
        showRunner = false,
        emptyHint,
        from,
    }: Props = $props();
    const runHref = (run: TaskRun) =>
        run.taskId
            ? `/tasks/${run.taskId}/runs/${run.id}${from ? `?from=${from}` : ""}`
            : undefined;

    // Ticks the relative times without a refetch.
    const clock = new TickingNow(1000);
    $effect(() => clock.start());

    // A narrow list (a phone, or a laptop window beside the sidebar) gets a
    // narrow table: the task over its time, and the status. Measured on
    // the filter bar, which spans the list; 0 until then, read as wide.
    let listWidth = $state(0);
    const wide = $derived(listWidth === 0 || listWidth >= 720);

    // Bulk ops + the Deleted filter are one capability, gated on the parent
    // wiring onBulk (task detail only; runner detail omits it).
    const bulkEnabled = $derived(!!onBulk && bulkOps.length > 0);
    const allowed = (op: RunBulkOp) => bulkOps.includes(op);

    let selectedRows = $state<TaskRun[]>([]);

    // From the canonical status list, so the filter offers every status a run
    // can have.
    const statusOptions: SelectOption[] = [
        { value: "", label: "All statuses" },
        ...STATION_RUN_STATUSES.map((s) => ({ value: s, label: RUN_STATUS[s].label })),
    ];

    const triggerOptions: SelectOption[] = [
        { value: "", label: "All triggers" },
        { value: "schedule", label: "Scheduled" },
        { value: "manual", label: "Manual" },
        { value: "success", label: "On success" },
        { value: "failure", label: "On failure" },
        { value: "service", label: "Service" },
    ];

    const deletedOptions: SelectOption[] = [
        { value: "", label: "Not deleted" },
        { value: "true", label: "Deleted" },
    ];

    // One declarative filter spec drives FilterBar, identical to every other
    // table. `startedAt` is a date range (-> startedAtFrom/startedAtTo). Status
    // stays inline; the rest collapse into the "Filters" popover. Deleted only
    // appears where bulk ops are wired (task detail), the same gate the
    // Restore/Re-run/Cancel/Delete row actions use, so runner-detail (no
    // onBulk) never offers a trash view it can't act on.
    const filterFields = $derived<FilterField[]>([
        { type: "select", key: "status", label: "Status", options: statusOptions, primary: true },
        { type: "select", key: "trigger", label: "Trigger", options: triggerOptions },
        { type: "number", key: "exitCode", label: "Exit code" },
        { type: "daterange", key: "startedAt", label: "Date" },
        ...(bulkEnabled && allowed("restore")
            ? [
                  {
                      type: "select",
                      key: "deleted",
                      label: "Deleted",
                      options: deletedOptions,
                  } as FilterField,
              ]
            : []),
    ]);

    // Seed once from the host's initial (URL) query.
    const iq = untrack(() => initialQuery);
    let filterValues = $state<FilterValues>(
        seedValues(
            untrack(() => filterFields),
            {
                status: iq?.status ?? "",
                trigger: iq?.trigger ?? "",
                exitCode: iq?.exitCode?.toString() ?? "",
                startedAtFrom: iq?.dateFrom ?? "",
                startedAtTo: iq?.dateTo ?? "",
                deleted: iq?.deleted ? "true" : "",
            },
        ),
    );
    // Outside filterValues: FilterBar has no searching picker for them.
    let taskFilter = $state(iq?.taskId ?? "");
    let runnerFilter = $state(iq?.runnerId ?? "");
    let sortKey = $state<RunQuery["sortKey"]>(iq?.sortKey ?? "startedAt");
    let sortDirection = $state<"asc" | "desc">(iq?.sortDirection ?? "desc");
    let pageSize = $state(iq?.pageSize ?? savedPageSize());
    // Time and Duration sort on the station; a click flips the direction,
    // newest or longest first on a new column.
    function handleSort(key: string) {
        if (key === sortKey) {
            sortDirection = sortDirection === "asc" ? "desc" : "asc";
        } else {
            sortKey = key as RunQuery["sortKey"];
            sortDirection = "desc";
        }
    }

    // The Deleted filter doubles as the trash/history view switch: row
    // actions (Restore vs Re-run/Cancel/Delete) and columns (Deleted vs
    // Duration) key off it.
    const trashView = $derived(filterValues.deleted === "true");

    // Column set: Time | (Task, as runner/task, in org-wide mode) | Status | Trigger |
    // then Duration, or Deleted in the trash view. A non-zero exit code rides
    // in Status: a column of dashes said nothing for most runs.
    // Only Task (org-wide) claims the spare width; otherwise the auto-layout grid spreads it across
    // these short columns in proportion to their content, so none wraps and
    // Time doesn't swallow the row.
    const wideColumns = $derived([
        { key: "startedAt", label: "Time", sortable: true, render: startedAtCell },
        ...(scope || showTask
            ? [
                  // width 100% + a zero-width cell body (taskCell): the column
                  // takes the spare width and a long name truncates instead
                  // of stretching the table past its container.
                  { key: "taskId", label: "Task", width: "100%", render: taskCell },
              ]
            : []),
        ...(showRunner ? [{ key: "runnerId", label: "Runner", render: runnerCell }] : []),
        { key: "status", label: "Status", render: statusCell },
        { key: "trigger", label: "Trigger", render: triggerCell },
        ...(trashView
            ? [
                  {
                      key: "deletedAt",
                      label: "Deleted",
                      align: "right" as const,
                      render: deletedAtCell,
                  },
              ]
            : [
                  {
                      key: "duration",
                      label: "Duration",
                      sortable: true,
                      align: "right" as const,
                      render: durationCell,
                  },
              ]),
    ]);

    // A narrow list keeps Task and Status, the time moving under the task's
    // name; without a Task column it keeps Time.
    const columns = $derived(
        wide
            ? wideColumns
            : wideColumns.filter((c) =>
                  [scope || showTask ? "taskId" : "startedAt", "runnerId", "status"].includes(
                      c.key,
                  ),
              ),
    );

    function parseExitCode(value: string): number | undefined {
        if (value.trim() === "") return undefined;
        const parsed = Number.parseInt(value, 10);
        return Number.isNaN(parsed) ? undefined : parsed;
    }

    // Map the FilterBar values + sort + page into the typed query the host
    // forwards to the API and mirrors to the URL.
    const query = $derived<RunQuery>({
        pageSize,
        sortKey,
        sortDirection,
        status: isBlank(filterValues.status)
            ? undefined
            : (filterValues.status as TaskRun["status"]),
        trigger: isBlank(filterValues.trigger)
            ? undefined
            : (filterValues.trigger as TaskRun["trigger"]),
        taskId: taskFilter || undefined,
        runnerId: runnerFilter || undefined,
        exitCode: parseExitCode(filterValues.exitCode ?? ""),
        dateFrom: filterValues.startedAtFrom || undefined,
        dateTo: filterValues.startedAtTo || undefined,
        deleted: trashView || undefined,
    });
    $effect(() => {
        onQueryChange?.(query);
    });

    // Excludes "deleted" itself: in the trash view that key is always
    // "active" (it's the toggle), which would otherwise make an
    // always-empty trash look like an over-filtered one.
    const hasActiveFilters = $derived(
        !!taskFilter ||
            !!runnerFilter ||
            filterFields
                .filter((f) => f.key !== "deleted")
                .some((f) =>
                    f.type === "daterange"
                        ? !isBlank(filterValues.startedAtFrom) || !isBlank(filterValues.startedAtTo)
                        : !isBlank(filterValues[f.key]),
                ),
    );

    function clearFilters() {
        for (const k of Object.keys(filterValues)) filterValues[k] = "";
        taskFilter = "";
        runnerFilter = "";
    }

    // A selection belongs to the page and view it was made on.
    $effect(() => {
        void [JSON.stringify(filterValues), taskFilter, runnerFilter, pages.after];
        selectedRows = [];
    });
</script>

{#snippet startedAtCell(row: TaskRun)}
    {@const href = trashView ? undefined : runHref(row)}
    {@const ago = formatAge(row.startedAt, clock.now)}
    <!-- How long ago, then the wall-clock time under it in the viewer's zone. -->
    <div class="leading-tight whitespace-nowrap" title={formatFullDateTime(row.startedAt)}>
        {#if href}
            <!-- A real link, so keyboard, middle-click and "open in new tab" work;
                 stopPropagation keeps the row's own click from navigating twice. -->
            <a
                {href}
                class="text-on-surface text-sm hover:underline"
                onclick={(e) => e.stopPropagation()}>{ago}</a
            >
        {:else}
            <span class="text-on-surface text-sm">{ago}</span>
        {/if}
        <div class="text-on-surface-faint text-xs tabular-nums">
            {formatRunTime(row.startedAt, clock.now)}
        </div>
    </div>
{/snippet}

{#snippet statusCell(row: TaskRun)}
    {@const cfg = RUN_STATUS[row.status]}
    <!-- Dot + label, the same shape as the overview and Tasks list. The
         org-wide table on a phone drops the exit code; the label stays so
         colour isn't the only signal. -->
    {@const dotOnly = !wide && (!!scope || showTask)}
    <span class="inline-flex items-center gap-2 text-sm whitespace-nowrap" title={cfg.description}>
        <span
            class="h-2 w-2 shrink-0 rounded-full {cfg.dotColor} {cfg.loading
                ? 'animate-pulse'
                : ''}"
        ></span>
        <span class={cfg.textColor}>{cfg.label}</span>
        {#if row.exitCode && !dotOnly}
            <!-- The label already carries the colour. -->
            <span class="text-on-surface-faint font-mono text-xs">exit {row.exitCode}</span>
        {/if}
    </span>
{/snippet}

{#snippet triggerCell(row: TaskRun)}
    {@const info = TRIGGER_DISPLAY[row.trigger]}
    <span class="text-on-surface-muted inline-flex items-center gap-1.5 text-xs whitespace-nowrap">
        <info.icon size={13} class="shrink-0" />
        {triggerLabel(row)}
    </span>
{/snippet}

{#snippet durationCell(row: TaskRun)}
    <!-- A run that never started has no duration: "0ms" would read as a real one. -->
    {#if row.hasStarted !== false && row.status !== "pending" && row.status !== "skip"}
        <span class="text-on-surface-muted font-mono text-xs whitespace-nowrap">
            {formatDuration(row.duration)}
        </span>
    {:else}
        <span class="text-on-surface-faint text-xs">&mdash;</span>
    {/if}
{/snippet}

{#snippet deletedAtCell(row: TaskRun)}
    {#if row.deletedAt}
        <span
            class="text-on-surface-muted text-xs whitespace-nowrap tabular-nums"
            title={formatFullDateTime(row.deletedAt)}
        >
            {formatAge(row.deletedAt, clock.now)}
        </span>
    {:else}
        <span class="text-on-surface-faint text-xs">&mdash;</span>
    {/if}
{/snippet}

{#snippet runnerCell(row: TaskRun)}
    <span class="text-on-surface-muted font-mono text-sm whitespace-nowrap">{row.runnerId}</span>
{/snippet}

{#snippet taskCell(row: TaskRun)}
    {#if wide}{@render wideTaskCell(row)}{:else}{@render narrowTaskCell(row)}{/if}
{/snippet}

{#snippet narrowTaskCell(row: TaskRun)}
    {@const href = trashView ? undefined : runHref(row)}
    {@const name = row.taskDisplayName ?? row.taskName ?? row.taskId ?? "—"}
    <!-- The name has the line to itself, the runner and time go under it. A
         real link, as in startedAtCell. -->
    <div class="w-0 min-w-full leading-tight">
        <div class="text-on-surface flex gap-1.5 text-sm">
            <svelte:element
                this={href ? "a" : "span"}
                {href}
                role={href ? undefined : "presentation"}
                class={["truncate", href && "hover:underline"]}
                title={row.taskName}
                onclick={href ? (e: MouseEvent) => e.stopPropagation() : undefined}
                >{name}</svelte:element
            >
            <span class="text-on-surface-faint shrink-0 tabular-nums">{runNumber(row)}</span>
        </div>
        <div
            class="text-on-surface-faint flex gap-1.5 text-xs"
            title={formatFullDateTime(row.startedAt)}
        >
            {#if scope}
                <span class="truncate">{row.runnerId}</span>
                <span aria-hidden="true">·</span>
            {/if}
            <span class="shrink-0">{formatAge(row.startedAt, clock.now)}</span>
        </div>
    </div>
{/snippet}

{#snippet wideTaskCell(row: TaskRun)}
    <!-- min-w-44 holds the column open for a runner/task pair (the
         table scrolls sideways instead); the w-0 row inside truncates. -->
    <div class="min-w-44">
        <span class="text-on-surface flex w-0 min-w-full gap-1.5 text-sm">
            {#if scope}
                <TaskRef
                    runnerId={row.runnerId}
                    name={row.taskDisplayName ?? row.taskName ?? row.taskId ?? "—"}
                    fullName={row.taskName}
                />
            {:else}
                <span class="truncate" title={row.taskName}
                    >{row.taskDisplayName ?? row.taskName ?? row.taskId ?? "—"}</span
                >
            {/if}
            <span class="text-on-surface-faint shrink-0 tabular-nums">{runNumber(row)}</span>
        </span>
    </div>
{/snippet}

{#snippet pager()}
    <CursorPager {pages} count={runs.length} bind:pageSize />
{/snippet}

<div class="flex flex-col space-y-4" bind:clientWidth={listWidth}>
    <CrudToolbar
        selectedCount={bulkEnabled ? selectedRows.length : 0}
        onClearSelection={() => (selectedRows = [])}
    >
        {#snippet filters()}
            {#if scope}
                <div class="w-56">
                    <SearchSelect
                        bind:value={taskFilter}
                        search={scope.searchTasks}
                        all="All tasks"
                    />
                </div>
                <div class="w-44">
                    <SearchSelect
                        bind:value={runnerFilter}
                        search={scope.searchRunners}
                        all="All runners"
                    />
                </div>
            {/if}
            <FilterBar fields={filterFields} bind:values={filterValues} />
        {/snippet}
        {#snippet bulkActions()}
            {#if onBulk}
                <RunBulkBar bind:selectedRows {onBulk} {bulkOps} {trashView} {service} />
            {/if}
        {/snippet}
    </CrudToolbar>
    <DataGrid
        footer={pagerVisible(pages, runs.length) ? pager : undefined}
        {columns}
        data={runs}
        selectable={bulkEnabled}
        bind:selectedRows
        {sortKey}
        {sortDirection}
        onSort={handleSort}
        {loading}
        compact
        hoverable
        emptyMessage={trashView ? "Trash is empty" : "No runs found"}
        rowKey="id"
        onRowClick={trashView ? undefined : onRowClick}
    >
        {#snippet emptyState()}
            <EmptyState
                title={trashView
                    ? hasActiveFilters
                        ? "No deleted runs match filters"
                        : "No deleted runs"
                    : hasActiveFilters
                      ? "No runs match filters"
                      : "No runs yet"}
                description={!trashView && !hasActiveFilters ? emptyHint : undefined}
                actions={hasActiveFilters ? clearAction : undefined}
            />
        {/snippet}
    </DataGrid>
</div>

{#snippet clearAction()}
    <Button variant="ghost" size="sm" onclick={clearFilters}>Clear filters</Button>
{/snippet}
