<script lang="ts">
    import type { CursorPages } from "../../utils/cursor-pages.svelte.js";
    import { onMount, untrack, type Snippet } from "svelte";
    import { alreadyReported, isLongRunningTask } from "@runwisp/station-common";
    import { Tabs, Card, PageContainer, AlertDialog, TickingNow } from "@runwisp/ui";

    import RunHistory from "./RunHistory.svelte";
    import TaskLiveLog from "./TaskLiveLog.svelte";
    import TaskEditTab from "./TaskEditTab.svelte";
    import ServiceStatusPanel from "./ServiceStatusPanel.svelte";
    import TaskDetailHeader from "./TaskDetailHeader.svelte";
    import RunParamsDialog from "./RunParamsDialog.svelte";
    import { taskParams } from "./params.js";
    import { nextScheduledRun, zonedClock } from "./next-run.js";
    import { serviceListState } from "./status-display.js";
    import OverriddenFieldsBanner from "./OverriddenFieldsBanner.svelte";
    import { setTaskOverrides } from "./overrides.js";

    import {
        Bell,
        CalendarClock,
        History,
        FileCode,
        SlidersHorizontal,
        RotateCcwClock,
        Radio,
    } from "@lucide/svelte";
    import type {
        Task,
        TaskRunner,
        TaskRun,
        TaskSchedule,
        RunQuery,
        RunBulkOp,
        TaskTrigger,
        ServiceStatus,
        ServiceControlAction,
    } from "./types.js";
    import type { FetchLogsFn, LogEvent } from "@runwisp/ui/log-console/types.js";
    import {
        createTaskDefinitionSnapshot,
        createTaskEditSnapshot,
        createTaskRuntimeSnapshot,
        createTaskSchedulesSnapshot,
        createTaskSchedulingSnapshot,
        normalizeTaskSchedules,
        pickTaskEditFields,
    } from "./task-detail-state.js";
    import { isDraftPayload } from "../../utils/detail-state.js";
    import { DetailPageState } from "../crud/detail-state.svelte.js";
    import { toast } from "@runwisp/ui/utils/toast.svelte.js";
    import { extractErrorMessage } from "@runwisp/ui/utils/error.js";
    import { formatRelativeTime } from "@runwisp/ui";
    import { runHealthLine, type RunHealth } from "../../utils/run-health.js";

    type TaskForm = ReturnType<typeof pickTaskEditFields>;

    let {
        task,
        runners,
        runs,
        runPages,
        runsLoading = false,
        runsInitialQuery,
        onRunsQueryChange,
        onRunsBulk,
        runsBulkOps,
        schedules = $bindable([]),
        onSave,
        onRunNow,
        canChooseInputs = false,
        onDelete,
        onDuplicate,
        onRunClick,
        runHref,
        liveRun,
        liveFetchLogs,
        serviceStatus = null,
        serviceStatusAvailable = false,
        onServiceControl,
        serviceControlActions,
        onRefreshServiceStatus,
        onClearOverrides,
        onSetEnabled,
        triggers = [],
        triggerTargets = [],
        onSearchTriggerTargets,
        onTriggersChange,
        initialTab,
        onTabChange,
        notifications,
        health = null,
        changes,
    } = $props<{
        task: Task;
        runners: TaskRunner[];
        runs?: TaskRun[];
        runPages: CursorPages;
        runsLoading?: boolean;
        runsInitialQuery?: RunQuery;
        onRunsQueryChange?: (query: RunQuery) => void;
        onRunsBulk?: (op: RunBulkOp, ids: string[]) => Promise<void>;
        runsBulkOps?: RunBulkOp[];
        schedules?: TaskSchedule[];
        /**
         * Write actions; omit for read-only members to hide their controls.
         * Without onSave the editors are read-only: no drafts, no leave guard.
         */
        onSave?: (updatedTask: Task & { taskSchedules: TaskSchedule[] }) => Promise<void>;
        /** inputValues: the parameters set in the Run now form, absent for the defaults. */
        onRunNow?: (task: Task, inputValues?: Record<string, string>) => Promise<void>;
        /** May set parameter values (tasks.run.inputs); otherwise Run now takes the defaults. */
        canChooseInputs?: boolean;
        onDelete?: (id: string) => Promise<void>;
        /** Opens New task as a copy of the task. */
        onDuplicate?: () => void;
        onRunClick?: (run: TaskRun) => void;
        /** A run's page; links each service instance to its run. */
        runHref?: (runId: string) => string;
        liveRun?: TaskRun | null;
        liveFetchLogs?: FetchLogsFn;
        /** Latest service supervisor snapshot (services only); null when none on hand. */
        serviceStatus?: ServiceStatus | null;
        serviceStatusAvailable?: boolean;
        /** Fire a start/stop/restart; resolves to whether the runner took delivery. */
        onServiceControl?: (action: ServiceControlAction) => Promise<boolean>;
        /** The service actions the viewer may fire; all by default. */
        serviceControlActions?: ServiceControlAction[];
        /** Force a status re-fetch. */
        onRefreshServiceStatus?: () => void;
        /**
         * Reset overridden fields of a runwisp.toml task to their TOML value
         * (empty array = all). Enables the reset controls; omit to hide them.
         */
        onClearOverrides?: (fields: string[]) => Promise<void>;
        /** Enable or disable the task right away; omit to hide the action. */
        onSetEnabled?: (enabled: boolean) => Promise<void>;
        /** Trigger chains fired by this task; shown with onTriggersChange. */
        triggers?: TaskTrigger[];
        /** name is what the picker shows: runner/task, since names repeat across runners. */
        triggerTargets?: { id: string; name: string }[];
        /** Searches the org's tasks for the trigger picker; answers through triggerTargets. */
        onSearchTriggerTargets?: (query: string) => void;
        onTriggersChange?: (triggers: TaskTrigger[]) => Promise<void>;
        /** Tab to open on (from the URL); falls back to the default for the task. */
        initialTab?: string;
        /** Called on every tab switch, so the page can keep it in the URL. */
        onTabChange?: (tabId: string) => void;
        /** The Notifications tab's content; no tab without it. */
        notifications?: Snippet;
        /** How the task's runs went lately, a line under the header. */
        health?: RunHealth | null;
        /** The Changes tab's content (who changed the task lately); no tab without it. */
        changes?: Snippet;
    }>();

    const isService = $derived(task.kind === "service");
    const fromToml = $derived(task.source === "toml");
    // A trashed task (dropped from its runwisp.toml) is frozen: no edits, no runs.
    const trashed = $derived(task.deletedAt != null);
    const canSave = $derived(!!onSave && !trashed);
    // Nothing to save to: the editors only show the task.
    const readonly = $derived(!canSave);

    // The server resets the values at once; pull them into the form too (it
    // loads once per task), keeping the user's other unsaved edits.
    async function resetOverrides(fields: string[]) {
        if (!onClearOverrides) return;
        const keys = fields.length > 0 ? fields : [...task.overriddenFields];
        const savedSchedules = JSON.parse(pageState.baselineSnapshot).schedules;
        await onClearOverrides(fields);
        pageState.adoptFields(task, keys);
        // adoptFields baselines the schedules on screen; unless they were
        // reset, those may hold unsaved edits, so keep the saved ones.
        if (!keys.includes("schedules")) {
            const baseline = JSON.parse(pageState.baselineSnapshot);
            baseline.schedules = savedSchedules;
            pageState.baselineSnapshot = JSON.stringify(baseline);
        }
    }

    setTaskOverrides({
        get toml() {
            return fromToml;
        },
        get fields() {
            return fromToml ? task.overriddenFields : [];
        },
        get values() {
            return task.tomlValues;
        },
        get reset() {
            return trashed || !onClearOverrides ? undefined : resetOverrides;
        },
    });

    const isLongRunning = $derived(isLongRunningTask(task.restartPolicy, task.concurrencyLimit));

    let liveLog: { onStream: (event: LogEvent) => void; reset: () => void } | null = $state(null);

    export function onStream(event: LogEvent) {
        liveLog?.onStream(event);
    }

    export function reset() {
        liveLog?.reset();
    }

    const pageState = new DetailPageState<Task, TaskForm, "definition" | "scheduling" | "runtime">({
        entityKey: "task",
        draftKeyPrefix: "runwisp:task-detail-draft",
        pickFormFields: pickTaskEditFields,
        createSnapshot: (form) => createTaskEditSnapshot(form, schedules),
        // A read-only viewer never edits, so never restores a stale draft.
        isDraftPayload: (draft, id): draft is { form: TaskForm } =>
            !readonly && isDraftPayload<TaskForm>(draft, id),
        sectionSnapshots: {
            definition: createTaskDefinitionSnapshot,
            scheduling: createTaskSchedulingSnapshot,
            runtime: createTaskRuntimeSnapshot,
        },
    });

    // Default to the most relevant tab: long-running tasks open on their live
    // log, everything else (services too: their instances top the Runs tab) on
    // history. Computed once at init (not via an effect) so re-selecting the
    // defaulted-away-from tab sticks; an effect keyed on activeEditTab would
    // snap "history" straight back to "live" and make the Runs tab un-clickable.
    let activeEditTab = $state(
        untrack(() =>
            initialTab
                ? initialTab
                : task.kind !== "service" &&
                    isLongRunningTask(task.restartPolicy, task.concurrencyLimit)
                  ? "live"
                  : "history",
        ),
    );

    // The service's live state, for the header chip and its controls.
    let serviceInFlight = $state<ServiceControlAction | null>(null);

    // Tab visibility follows the *edited* kind, not the saved one: flipping the
    // Task/Service switch hides Scheduling immediately, before a save.
    const isServiceForm = $derived(pageState.form.kind === "service");

    // A service has no schedules; don't strand the user on a vanishing tab.
    // Live likewise, when the page moves to (or a ?tab= link opens) a task
    // that isn't long-running.
    $effect(() => {
        if (isServiceForm && activeEditTab === "scheduling") activeEditTab = "definition";
        if (activeEditTab === "live" && !(isLongRunning && !isService)) activeEditTab = "history";
        // A stale or mistyped ?tab= would leave the page blank.
        const known = [
            "live",
            "history",
            "definition",
            "scheduling",
            "runtime",
            ...(notifications ? ["notifications"] : []),
            ...(changes ? ["changes"] : []),
        ];
        if (!known.includes(activeEditTab)) activeEditTab = "history";
    });

    // Ticks "Last run" and "Next run" without a refetch.
    const clock = new TickingNow(1000);
    $effect(() => clock.start());

    // "Last run": when the task's newest run started, or was created when it
    // never started (the route fills lastRunAt), so it dates the run the
    // status comes from.
    const lastRunText = $derived(
        task.lastRunAt ? formatRelativeTime(task.lastRunAt, clock.now) : "",
    );

    // Next scheduled fire, for the header and the empty Runs tab.
    const nextRun = $derived(nextScheduledRun(schedules, task));
    const nextRunText = $derived(
        task.enabled && nextRun ? formatRelativeTime(nextRun.at, clock.now) : "",
    );
    // In the viewer's zone like every other time; the schedule's own zone on hover.
    const nextRunClock = $derived(nextRun ? zonedClock(nextRun.at) : "");
    const nextRunZoneClock = $derived.by(() => {
        const zoned = nextRun?.zone ? zonedClock(nextRun.at, nextRun.zone) : "";
        return zoned === nextRunClock ? "" : zoned;
    });

    const currentTask = $derived({ ...task, ...pageState.form });
    // Against the saved baseline (it holds the schedules too), so the tab's
    // dot agrees with "Save changes" and survives a reload that kept the edits.
    const isSchedulesDirty = $derived.by(() => {
        if (!pageState.baselineSnapshot) return false;
        const saved = JSON.parse(pageState.baselineSnapshot).schedules;
        return createTaskSchedulesSnapshot(schedules) !== saved;
    });

    // Runs per loaded task, not per schedule edit (hence untrack).
    $effect(() => {
        if (!task.id) return;
        untrack(() => {
            if (schedules.some((s: TaskSchedule) => s.nextRunAt instanceof Date)) {
                schedules = normalizeTaskSchedules(schedules);
            }
            pageState.loadEntity(task, task.id);
        });
    });

    $effect(() => {
        if (!readonly) pageState.$effect_persistDraft();
    });

    onMount(() => (readonly ? undefined : pageState.attachNavigationProtection()));

    function handleWindowKeydown(event: KeyboardEvent) {
        if (!readonly) pageState.handleWindowKeydown(event, handleSave);
    }

    async function handleSave(): Promise<boolean> {
        if (!onSave || readonly) return false;
        // A failure throws through to pageState, which toasts it once.
        return pageState.handleSave(async () => {
            // A service can't have schedules, and its Scheduling tab is hidden,
            // so the ones left from its task days go instead of failing the save.
            await onSave?.({ ...currentTask, taskSchedules: isServiceForm ? [] : schedules });
            return { success: true };
        });
    }

    let isRunningTask = $state(false);

    // Run now on an offline runner only queues the run; say so before, not after.
    let offlineConfirmOpen = $state(false);
    const runner = $derived(runners.find((r: TaskRunner) => r.id === task.runnerId));
    const runnerOffline = $derived(runner?.online === false);
    const serviceState = $derived(
        serviceListState(serviceStatusAvailable ? serviceStatus : null, runnerOffline),
    );

    // A task with parameters asks for their values first, if the viewer may set them.
    let paramsOpen = $state(false);

    /** Run now as the header's button does: parameters, then the offline confirm. */
    export function requestRunNow() {
        if (canChooseInputs && taskParams(task).length > 0) paramsOpen = true;
        else if (runnerOffline) offlineConfirmOpen = true;
        else void handleRunNow();
    }

    async function handleRunNow(inputValues?: Record<string, string>) {
        if (isRunningTask) return;
        isRunningTask = true;
        try {
            // Run now dispatches the saved task, so save pending edits first;
            // otherwise the user runs the old script without noticing.
            if (canSave && pageState.hasUnsavedChanges && !(await handleSave())) return;
            // No success toast: onRunNow opens the new run's page.
            await onRunNow?.(task, inputValues);
        } catch (err) {
            if (!alreadyReported(err))
                toast.error(extractErrorMessage(err, "Failed to start the run"));
        } finally {
            isRunningTask = false;
        }
    }
</script>

<svelte:window onkeydown={handleWindowKeydown} />

<PageContainer class="space-y-5">
    <TaskDetailHeader
        {task}
        serviceStatus={serviceStatusAvailable ? serviceStatus : null}
        {serviceState}
        {lastRunText}
        {nextRunText}
        {nextRunClock}
        {nextRunZoneClock}
        healthText={isService ? "" : runHealthLine(health, clock.now, task.lastRunAt)}
        dirty={canSave && pageState.hasUnsavedChanges}
        saving={pageState.isSaving}
        onSave={() => void handleSave()}
        onRunNow={onRunNow ? requestRunNow : undefined}
        runningNow={isRunningTask}
        {onSetEnabled}
        {onDelete}
        {onDuplicate}
        {onServiceControl}
        {serviceControlActions}
        {onRefreshServiceStatus}
        {runner}
        bind:serviceInFlight
    />

    {#if onClearOverrides && fromToml && !trashed && task.overriddenFields.length > 0}
        <OverriddenFieldsBanner fields={task.overriddenFields} onClear={resetOverrides} />
    {/if}

    <!-- Phones drop the tab icons and scroll the row rather than the page. The
         scrollbar is hidden, so the row fades out at its right edge to show
         there is more; the padding lets the last tab scroll clear of the fade. -->
    <Tabs
        tabs={[
            ...(isLongRunning && !isService ? [{ id: "live", label: "Live", icon: Radio }] : []),
            { id: "history", label: "Runs", icon: RotateCcwClock },
            {
                id: "definition",
                label: "Definition",
                icon: FileCode,
                dirty: pageState.getSectionDirty("definition"),
            },
            ...(isServiceForm
                ? []
                : [
                      {
                          id: "scheduling",
                          label: "Scheduling",
                          icon: CalendarClock,
                          dirty: pageState.getSectionDirty("scheduling") || isSchedulesDirty,
                      },
                  ]),
            {
                id: "runtime",
                label: "Settings",
                icon: SlidersHorizontal,
                dirty: pageState.getSectionDirty("runtime"),
            },
            ...(notifications ? [{ id: "notifications", label: "Notifications", icon: Bell }] : []),
            ...(changes ? [{ id: "changes", label: "Changes", icon: History }] : []),
        ]}
        bind:activeTab={activeEditTab}
        onChange={onTabChange}
        variant="underline"
        scrollable
        class="w-full max-sm:[&_[role=tablist]]:pr-8 max-sm:[&_nav_button]:px-3 max-sm:[&_nav_svg]:hidden [&>.overflow-x-auto]:[scrollbar-width:none] max-sm:[&>.overflow-x-auto]:[mask-image:linear-gradient(to_right,black_calc(100%_-_2rem),transparent)]"
    >
        {#snippet children(tabId)}
            <div>
                {#if tabId === "live"}
                    <TaskLiveLog
                        bind:this={liveLog}
                        run={liveRun}
                        fetchLogs={liveFetchLogs}
                        {onRunClick}
                    />
                {:else if tabId === "history"}
                    {#if isService}
                        <div class="mb-5">
                            <ServiceStatusPanel
                                status={serviceStatus}
                                available={serviceStatusAvailable}
                                {runnerOffline}
                                busy={!!serviceInFlight}
                                {runHref}
                            />
                        </div>
                    {/if}
                    <Card padding="none">
                        <RunHistory
                            runs={runs ?? []}
                            pages={runPages}
                            loading={runsLoading}
                            initialQuery={runsInitialQuery}
                            onQueryChange={onRunsQueryChange}
                            onRowClick={onRunClick}
                            onBulk={onRunsBulk}
                            bulkOps={runsBulkOps}
                            service={isService}
                            emptyHint={isService
                                ? "Each start of an instance shows up here as a run."
                                : nextRunText && !runnerOffline
                                  ? `The next run is ${nextRunText} (${nextRunClock}), or press Run now above.`
                                  : "Press Run now above to start one."}
                        />
                    </Card>
                {:else if tabId === "notifications"}
                    {@render notifications?.()}
                {:else if tabId === "changes"}
                    {@render changes?.()}
                {:else if !pageState.loaded}
                    <!-- The form fills in from an effect after the first render;
                         the editors below bind to its fields, so wait for it
                         (matters when ?tab= opens straight onto one). -->
                {:else}
                    <TaskEditTab
                        {tabId}
                        bind:form={pageState.form}
                        bind:schedules
                        {task}
                        {runners}
                        {readonly}
                        {triggers}
                        {triggerTargets}
                        {onSearchTriggerTargets}
                        onTriggersChange={trashed ? undefined : onTriggersChange}
                    />
                {/if}
            </div>
        {/snippet}
    </Tabs>
</PageContainer>

<AlertDialog
    bind:open={offlineConfirmOpen}
    title="{task.runnerId} is offline"
    description="The run will wait until the runner reconnects, then start."
    confirmLabel="Queue run"
    confirmVariant="primary"
    cancelLabel="Cancel"
    onConfirm={() => handleRunNow()}
/>

<RunParamsDialog bind:open={paramsOpen} {task} offline={runnerOffline} onRun={handleRunNow} />

<AlertDialog
    bind:open={pageState.leaveGuardModalOpen}
    title="Leave with unsaved changes?"
    description="You have unsaved task edits. If you leave now, those changes will be lost."
    confirmLabel="Leave without saving"
    cancelLabel="Stay"
    confirmVariant="danger"
    onConfirm={() => pageState.confirmLeaveNavigation()}
    onCancel={() => pageState.cancelLeaveNavigation()}
/>
