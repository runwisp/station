<script lang="ts">
    import PageTitle from "../PageTitle.svelte";
    import { savedPageSize } from "../../utils/page-size.js";
    import { untrack } from "svelte";
    import { nameList, taskRef } from "@runwisp/station-common";
    import {
        Button,
        PageContainer,
        DataGrid,
        isBlank,
        type FilterField,
        type FilterValues,
        type TableQuery,
        seedValues,
        FilterBar,
        Select,
        AlertDialog,
        EmptyState,
        LinkButton,
        TickingNow,
    } from "@runwisp/ui";
    import CrudToolbar from "../crud/CrudToolbar.svelte";
    import CursorPager, { pagerVisible } from "../crud/CursorPager.svelte";
    import type { CursorPages } from "../../utils/cursor-pages.svelte.js";

    import { Plus, Trash, Play, Zap, Server, Trash2 } from "@lucide/svelte";
    import { toast } from "@runwisp/ui/utils/toast.svelte.js";
    import type { SelectOption } from "@runwisp/ui/components/Select.svelte";
    import type { TaskRow } from "./types.js";
    import TaskScheduleCell from "./TaskScheduleCell.svelte";
    import TaskNameCell from "./TaskNameCell.svelte";
    import TaskLastRunCell from "./TaskLastRunCell.svelte";
    import TaskRowActions from "./TaskRowActions.svelte";
    import { copiesOf } from "./task-rows.js";

    let {
        tasks = [] as TaskRow[],
        searchRunners,
        hasRunners = true,
        pages,
        removedCount = 0,
        showRemoved = $bindable(false),
        onCreate,
        canConnectRunner = false,
        canEdit = false,
        onEdit,
        onDuplicate,
        onDelete,
        onRunNow,
        onRunMany,
        initialQuery,
        onQueryChange,
        loading = false,
    } = $props<{
        /** The page on screen; the host loads it for the emitted query. */
        tasks: TaskRow[];
        /** The runner filter's picker: options matching the query (values are runner ids). */
        searchRunners: (query: string) => Promise<SelectOption[]>;
        /** False when the org has no runner yet: the empty state says to connect one. */
        hasRunners?: boolean;
        pages: CursorPages;
        /** Tasks in the trash; the Removed view shows them. */
        removedCount?: number;
        showRemoved?: boolean;
        /** True until the first fetch lands, so the empty state doesn't flash. */
        loading?: boolean;
        /**
         * Write actions (onCreate, onDelete, ...): omit for read-only members to
         * hide controls. onDelete and onRunNow report their own failures (and
         * reject); the page reports success.
         */
        /** runnerId: the runner the list is filtered to, to start the task on. */
        onCreate?: (runnerId?: string) => void;
        /** Shows the empty state's Connect runner button (runners.manage.create + .tokens). */
        canConnectRunner?: boolean;
        /** Labels the row's open action "Edit configuration" over "View configuration". */
        canEdit?: boolean;
        /** Opens the task; a row with several copies opens it on all its runners. */
        onEdit: (task: TaskRow) => void;
        /** Opens New task as a copy of the task. */
        onDuplicate?: (task: TaskRow) => void;
        /** Deletes these task copies (ids), across runners. */
        onDelete?: (ids: string[]) => Promise<void>;
        /** Starts one copy's run and opens it; a task with parameters (hasParams) goes to its page to ask for them. */
        onRunNow?: (task: TaskRow) => Promise<void>;
        /** Starts a run of each copy and reports the outcome itself. */
        onRunMany?: (tasks: TaskRow[]) => Promise<void>;
        initialQuery?: TableQuery;
        onQueryChange?: (query: TableQuery) => void;
    }>();

    // The search runs on the station: it matches name, runner, group and id.
    // The runner filter is a picker beside it that searches the station.
    const filterFields: FilterField[] = [
        {
            type: "search",
            key: "q",
            fields: ["name", "runnerId", "group", "id"],
            placeholder: "Filter tasks…",
        },
        {
            type: "select",
            key: "status",
            label: "Status",
            primary: true,
            options: [
                { value: "", label: "Any status" },
                { value: "failing", label: "Failing" },
                { value: "disabled", label: "Disabled" },
                { value: "stopped", label: "Stopped by hand" },
            ],
        },
    ];

    // Seed once from the host's initial (URL-derived) query; untracked reads
    // (neither mutates after mount) avoid state_referenced_locally. filterFields
    // is derived, but seedValues only reads its static keys.
    const iq = untrack(() => initialQuery);

    let selectedRows = $state<TaskRow[]>([]);
    let filterValues = $state<FilterValues>(seedValues(filterFields, iq?.values));
    const seededRunner = String(iq?.values?.runner ?? "").replace(/^all$/, "");
    let runnerFilter = $state(seededRunner);

    // Each search answers with its options; only the newest answer lands.
    let runnerOptions = $state<SelectOption[]>(
        seededRunner ? [{ value: seededRunner, label: seededRunner }] : [],
    );
    let runnerSeq = 0;
    async function searchRunnerOptions(q: string) {
        const seq = ++runnerSeq;
        const found = await searchRunners(q);
        if (seq !== runnerSeq) return;
        // Keep the picked runner listed so the trigger still shows it.
        const kept =
            runnerFilter && !found.some((o: SelectOption) => o.value === runnerFilter)
                ? [{ value: runnerFilter, label: runnerFilter }]
                : [];
        runnerOptions = [{ value: "", label: "All runners" }, ...kept, ...found];
    }
    let currentSortKey = $state<string | undefined>(iq?.sortKey);
    let currentSortDir = $state<"asc" | "desc" | undefined>(iq?.sortDir);
    // The group order until a click on Task; then A–Z, Z–A and back.
    function handleSort(key: string) {
        if (currentSortKey !== key) {
            currentSortKey = key;
            currentSortDir = "asc";
        } else if (currentSortDir === "asc") {
            currentSortDir = "desc";
        } else {
            currentSortKey = undefined;
            currentSortDir = undefined;
        }
    }
    let currentPageSize = $state(iq?.pageSize ?? savedPageSize());
    let isListLoading = $state(false);
    let listConfirmOpen = $state(false);
    let listToDelete = $state<TaskRow[]>([]);

    // Tasks their runner's runwisp.toml dropped sit in the trash, a view of
    // their own: they don't run, and only they (and Station tasks) delete.
    $effect(() => {
        if (removedCount === 0) showRemoved = false;
    });
    // A selection belongs to the page it was made on.
    $effect(() => {
        void pages.after;
        selectedRows = [];
    });
    const filtering = $derived(
        !!runnerFilter || Object.values(filterValues).some((v) => !isBlank(v) && v !== "all"),
    );
    // A row acts on its copies, each by the rules of one task: only Station
    // and removed copies delete; a service is never dispatched as a one-off run.
    const deletableCopy = (t: TaskRow) => t.source === "station" || t.deletedAt != null;
    const runnableCopy = (t: TaskRow) => t.kind !== "service" && t.enabled && t.deletedAt == null;
    const deletable = (t: TaskRow) => copiesOf(t).some(deletableCopy);
    const deletableSelected = $derived(selectedRows.filter(deletable));
    // Rows with a copy that can start, and those copies.
    const runnableRows = $derived(
        selectedRows.filter((t: TaskRow) => copiesOf(t).some(runnableCopy)),
    );
    const startableSelected = $derived(
        selectedRows.flatMap((t: TaskRow) => copiesOf(t).filter(runnableCopy)),
    );
    // A task missing a required parameter value can't run without its page.
    const runnableSelected = $derived(startableSelected.filter((t: TaskRow) => !t.needsParams));
    const needParamsSelected = $derived(startableSelected.filter((t: TaskRow) => t.needsParams));

    const query = $derived<TableQuery>({
        values: runnerFilter ? { ...filterValues, runner: runnerFilter } : filterValues,
        sortKey: currentSortKey,
        sortDir: currentSortDir,
        page: 1,
        pageSize: currentPageSize,
    });
    $effect(() => onQueryChange?.(query));

    // Ticks the relative times without a refetch.
    const clock = new TickingNow(1000);
    // The list's own width, not the viewport's: beside the sidebar a laptop
    // window is as narrow as a tablet. 0 until measured, read as wide.
    let listWidth = $state(0);
    const wide = $derived(listWidth === 0 || listWidth >= 680);
    $effect(() => clock.start());

    const runnerOffline = (t: TaskRow) => t.runnerOnline === false;

    // "Delete nightly/backup?" for one task, "Delete backup on 3 runners?"
    // for one on several, "Delete 3 tasks?" for several.
    const deleteCopies = $derived(
        listToDelete.flatMap((t: TaskRow) => copiesOf(t).filter(deletableCopy)),
    );
    const deleteName = $derived.by(() => {
        if (listToDelete.length !== 1) return "";
        const t = listToDelete[0];
        return deleteCopies.length > 1
            ? `${t.name} on ${deleteCopies.length} runners`
            : taskRef(deleteCopies[0]?.runnerId ?? t.runnerId, t.name);
    });

    function listPromptDelete(rows: TaskRow[]) {
        listToDelete = rows;
        listConfirmOpen = true;
    }

    async function handleConfirmDelete() {
        listConfirmOpen = false;
        isListLoading = true;
        try {
            await onDelete?.(deleteCopies.map((t: TaskRow) => t.id));
            selectedRows = [];
            toast.success(
                `Deleted ${listToDelete.length} task${listToDelete.length === 1 ? "" : "s"}`,
            );
        } catch {
            // onDelete reported it; keep the selection for a retry.
        } finally {
            isListLoading = false;
        }
    }

    // The row shows "Starting…" until onRunNow opens the new run, and a
    // second click meanwhile can't start a second run.
    let startingId = $state<string | null>(null);

    // Run now on an offline runner only queues the run; say so before, as
    // the task page does.
    let queueOpen = $state(false);
    let queueTitle = $state("");
    let queueAction = () => {};
    function confirmQueue(title: string, action: () => void) {
        queueTitle = title;
        queueAction = action;
        queueOpen = true;
    }

    let runningMany = $state(false);
    function requestRunMany() {
        const offline = [
            ...new Set(runnableSelected.filter(runnerOffline).map((t: TaskRow) => t.runnerId)),
        ];
        if (offline.length > 0) {
            confirmQueue(
                `${nameList(offline)} ${offline.length === 1 ? "is" : "are"} offline`,
                handleRunMany,
            );
        } else void handleRunMany();
    }
    async function handleRunMany() {
        if (runningMany) return;
        runningMany = true;
        const skipped = needParamsSelected;
        try {
            if (skipped.length > 0) {
                toast.warning(
                    `Skipped ${nameList(skipped.map((t: TaskRow) => taskRef(t.runnerId, t.displayName)))}: ` +
                        `${skipped.length === 1 ? "it needs" : "they need"} parameter values. Run ${skipped.length === 1 ? "it" : "each"} from its page.`,
                );
            }
            if (runnableSelected.length > 0) await onRunMany?.(runnableSelected);
            selectedRows = [];
        } finally {
            runningMany = false;
        }
    }
    function requestRunNow(task: TaskRow) {
        // A task with parameters asks on its page, which confirms the queue itself.
        const offline = task.hasParams
            ? []
            : [
                  ...new Set(
                      copiesOf(task)
                          .filter(runnerOffline)
                          .map((t: TaskRow) => t.runnerId),
                  ),
              ];
        if (offline.length > 0) {
            confirmQueue(
                `${nameList(offline)} ${offline.length === 1 ? "is" : "are"} offline`,
                () => void handleRunNow(task),
            );
        } else void handleRunNow(task);
    }
    async function handleRunNow(task: TaskRow) {
        if (startingId) return;
        // A task on several runners starts a run on each and stays here.
        if (copiesOf(task).length > 1 && !task.hasParams) {
            startingId = task.id;
            try {
                await onRunMany?.(copiesOf(task).filter(runnableCopy));
            } finally {
                startingId = null;
            }
            return;
        }
        startingId = task.id;
        try {
            // No success toast: onRunNow opens the run, which says it started.
            await onRunNow?.(task);
        } catch {
            // onRunNow reported it.
        } finally {
            startingId = null;
        }
    }
</script>

{#snippet taskNameCell(row: TaskRow)}
    <TaskNameCell {row} now={clock.now} />
{/snippet}

{#snippet taskScheduleCell(row: TaskRow)}
    <TaskScheduleCell {row} runnerOffline={runnerOffline(row)} now={clock.now} />
{/snippet}

{#snippet taskLastRunCell(row: TaskRow)}
    <TaskLastRunCell {row} starting={startingId === row.id} {wide} now={clock.now} />
{/snippet}

{#snippet taskAction(row: TaskRow)}
    <TaskRowActions
        {row}
        starting={startingId != null}
        deletable={deletable(row)}
        onRunNow={onRunNow ? () => requestRunNow(row) : undefined}
        {canEdit}
        onEdit={() => onEdit(row)}
        onDuplicate={onDuplicate ? () => onDuplicate(row) : undefined}
        onDelete={onDelete ? () => listPromptDelete([row]) : undefined}
    />
{/snippet}

<PageContainer>
    <PageTitle title="Tasks & Services">
        {#snippet actions()}
            {#if onCreate}
                <Button
                    size="sm"
                    variant="primary"
                    onclick={() => onCreate(runnerFilter || undefined)}
                >
                    {#snippet icon()}<Plus size={16} />{/snippet}
                    New task
                </Button>
            {/if}
        {/snippet}
    </PageTitle>

    <div class="flex flex-col space-y-4" bind:clientWidth={listWidth}>
        <CrudToolbar
            selectedCount={selectedRows.length}
            onClearSelection={() => (selectedRows = [])}
        >
            {#snippet filters()}
                <div class="w-44">
                    <Select
                        bind:value={runnerFilter}
                        options={runnerOptions}
                        searchable
                        onsearch={searchRunnerOptions}
                        placeholder="All runners"
                    />
                </div>
                <FilterBar fields={filterFields} bind:values={filterValues} />
                {#if removedCount > 0}
                    <Button
                        variant={showRemoved ? "primary" : "ghost"}
                        size="sm"
                        onclick={() => {
                            showRemoved = !showRemoved;
                            selectedRows = [];
                        }}
                        title="Tasks their runner's runwisp.toml no longer declares"
                    >
                        {#snippet icon()}<Trash2 size={14} />{/snippet}
                        {showRemoved ? "Back to tasks" : `Removed (${removedCount})`}
                    </Button>
                {/if}
            {/snippet}
            {#snippet bulkActions()}
                {#if onRunMany && startableSelected.length > 0}
                    <Button
                        variant="secondary"
                        size="sm"
                        loading={runningMany}
                        title={runnableRows.length < selectedRows.length ||
                        needParamsSelected.length > 0
                            ? "Services, disabled and removed tasks, and tasks that need parameter values, are skipped"
                            : runnableSelected.length > runnableRows.length
                              ? `Starts ${runnableSelected.length} runs, one per runner`
                              : undefined}
                        onclick={requestRunMany}
                    >
                        {#snippet icon()}<Play size={14} />{/snippet} Run {runnableRows.length}
                    </Button>
                {/if}
                {#if onDelete && deletableSelected.length > 0}
                    <Button
                        variant="secondary"
                        size="sm"
                        title={deletableSelected.length < selectedRows.length
                            ? "runwisp.toml tasks are skipped: disable them, or remove them from the TOML"
                            : undefined}
                        onclick={() => listPromptDelete(deletableSelected)}
                    >
                        {#snippet icon()}<Trash size={14} />{/snippet} Delete {deletableSelected.length}
                    </Button>
                {/if}
            {/snippet}
        </CrudToolbar>

        {#snippet pager()}
            <CursorPager {pages} count={tasks.length} bind:pageSize={currentPageSize} />
        {/snippet}
        <DataGrid
            footer={pagerVisible(pages, tasks.length) ? pager : undefined}
            columns={[
                {
                    key: "name",
                    label: "Name",
                    width: "100%",
                    sortable: true,
                    render: taskNameCell,
                },
                // A narrow list keeps the name and the last run's dot (the name's
                // glyph tells scheduled from manual), without the select
                // boxes; the row opens the rest.
                ...(wide ? [{ key: "schedule", label: "Schedule", render: taskScheduleCell }] : []),
                { key: "lastRun", label: wide ? "Last run" : "", render: taskLastRunCell },
            ]}
            data={tasks}
            selectable={wide && (!!onDelete || !!onRunMany)}
            bind:selectedRows
            sortKey={currentSortKey}
            sortDirection={currentSortDir}
            onSort={handleSort}
            stickyHeader
            class="[&_th]:whitespace-nowrap"
            loading={isListLoading || loading}
            emptyState={tasks.length === 0 && pages.index === 0 && !showRemoved && !filtering
                ? tasksEmpty
                : undefined}
            emptyMessage="No tasks match your filters."
        >
            {#snippet rowAction(row)}
                {@render taskAction(row)}
            {/snippet}
        </DataGrid>
    </div>

    <AlertDialog
        bind:open={queueOpen}
        title={queueTitle}
        description="The run will wait until the runner reconnects, then start."
        confirmLabel="Queue run"
        confirmVariant="primary"
        cancelLabel="Cancel"
        onConfirm={() => queueAction()}
    />

    <AlertDialog
        bind:open={listConfirmOpen}
        title={deleteName ? `Delete ${deleteName}?` : `Delete ${listToDelete.length} tasks?`}
        confirmLabel="Delete"
        onConfirm={handleConfirmDelete}
    >
        <div class="text-on-surface-muted">
            {#if deleteName}
                Delete <strong class="break-all">{deleteName}</strong>, with its schedules and runs?
                This can't be undone.
            {:else}
                Delete <strong>{listToDelete.length} tasks</strong>, with their schedules and runs?
                This can't be undone.
            {/if}
        </div>
    </AlertDialog>
</PageContainer>

{#snippet tasksEmpty()}
    {#if !hasRunners}
        <EmptyState
            icon={Server}
            title="Connect a runner first"
            description="Tasks run on a runner: the RunWisp daemon on one of your machines. Connect one, then create your first task."
        >
            {#snippet actions()}
                {#if canConnectRunner}
                    <LinkButton variant="primary" href="/runners/connect">Connect runner</LinkButton
                    >
                {/if}
            {/snippet}
        </EmptyState>
    {:else}
        <EmptyState
            icon={Zap}
            title="No tasks yet"
            description="A task is a script your runner executes, on demand or on a schedule."
        >
            {#snippet actions()}
                {#if onCreate}
                    <Button variant="primary" onclick={() => onCreate(runnerFilter || undefined)}>
                        {#snippet icon()}<Plus size={16} />{/snippet}
                        New task
                    </Button>
                {/if}
            {/snippet}
        </EmptyState>
    {/if}
{/snippet}
