<script lang="ts">
    import { toastFailure } from "../../utils/toast-failure.js";
    import { onMount, untrack } from "svelte";
    import { isLongRunningTask } from "@runwisp/station-common";
    import { PageContainer, AlertDialog } from "@runwisp/ui";

    import TaskDetailTabs from "./TaskDetailTabs.svelte";
    import TaskDetailHeader from "./TaskDetailHeader.svelte";
    import RunParamsDialog from "./RunParamsDialog.svelte";
    import QueueRunDialog from "../QueueRunDialog.svelte";
    import { taskParams } from "./params.js";
    import { taskRunStats } from "./run-stats.svelte.js";
    import { serviceListState } from "./status-display.js";
    import OverriddenFieldsBanner from "./OverriddenFieldsBanner.svelte";
    import TaskSaveBar from "./TaskSaveBar.svelte";
    import { overrideLabel, runnerNames, setTaskOverrides } from "./overrides.js";
    import { scriptProblem } from "./task-script-schema.js";
    import { syncRunnerForm } from "./runner-form.svelte.js";
    import type { PendingLine } from "./runner-edits.js";

    import type { Task, TaskRunner, TaskSchedule, ServiceControlAction } from "./types.js";
    import type { TaskDetailPageProps } from "./task-detail-props.js";
    import type { LogEvent } from "@runwisp/ui/log-console/types.js";
    import {
        createTaskDefinitionSnapshot,
        createTaskEditSnapshot,
        createTaskRuntimeSnapshot,
        createTaskSchedulesSnapshot,
        createTaskSchedulingSnapshot,
        draftSafeForm,
        normalizeTaskSchedules,
        pickTaskEditFields,
    } from "./task-detail-state.js";
    import { createDraftPayload, isDraftPayload } from "../../utils/detail-state.js";
    import { DetailPageState } from "../crud/detail-state.svelte.js";
    import { toast } from "@runwisp/ui/utils/toast.svelte.js";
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
        onSaveRunners,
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
        health: healthData = null,
        changes,
        runnerScope,
        secretsBlockedReason,
    }: TaskDetailPageProps = $props();

    // A task on several runners: each runner keeps its own drafts, and the
    // save bar saves them (runner-edits.ts).
    const scope = $derived(runnerScope && runnerScope.copies.length > 1 ? runnerScope : undefined);
    // Several runners picked: task is the first, the runs are every picked
    // runner's, and what one runner shows (live log, its presence) is left out.
    const multi = $derived(!!scope && scope.selected.length > 1);

    const isService = $derived(task.kind === "service");
    const fromToml = $derived(task.source === "toml");
    // A trashed task (dropped from its runwisp.toml) is frozen: no edits, no runs.
    const trashed = $derived(task.deletedAt != null);
    const canSave = $derived(!!(scope ? onSaveRunners : onSave) && !trashed);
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
        get scope() {
            if (!scope) return undefined;
            const { copies, selected, select, drafts } = scope;
            return { copies, selected, select, drafts, readonly, name: task.name };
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
        // localStorage never holds a secret's value.
        createDraftPayload: (id, form) => createDraftPayload(id, draftSafeForm(form, task)),
        // A read-only viewer never edits, so never restores a stale draft;
        // runner drafts aren't kept across reloads.
        isDraftPayload: (draft, id): draft is { form: TaskForm } =>
            !readonly && !scope && isDraftPayload<TaskForm>(draft, id),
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

    // Several runners picked: the run stats cover each one's copy.
    const runStats = taskRunStats({
        task: () => task,
        schedules: () => schedules,
        copies: () =>
            multi ? scope!.copies.filter((c) => scope!.selected.includes(c.runnerId)) : null,
        health: () => healthData,
        runnerOffline: () => runnerOffline,
    });

    const currentTask = $derived({ ...task, ...pageState.form });
    // Against the saved baseline (it holds the schedules too), so the tab's
    // dot agrees with "Save changes" and survives a reload that kept the edits.
    const isSchedulesDirty = $derived.by(() => {
        if (!pageState.baselineSnapshot) return false;
        const saved = JSON.parse(pageState.baselineSnapshot).schedules;
        return createTaskSchedulesSnapshot(schedules) !== saved;
    });

    // Runs per loaded task, not per schedule edit (hence untrack), and once
    // the runner's drafts are on hand.
    $effect(() => {
        if (!task.id) return;
        const ready = !!scope?.drafts.has(task.runnerId);
        untrack(() => {
            if (schedules.some((s: TaskSchedule) => s.nextRunAt instanceof Date)) {
                schedules = normalizeTaskSchedules(schedules);
            }
            pageState.loadEntity(task, task.id);
            if (ready) runnerForm.show(pageState.hasUnsavedChanges);
        });
    });
    const runnerForm = syncRunnerForm({
        scope: () => scope,
        runnerId: () => task.runnerId,
        form: () => pageState.form,
        schedules: () => schedules,
        set: (form, s) => {
            pageState.form = form;
            schedules = s;
        },
    });
    const dirty = $derived(scope ? scope.drafts.edited.length > 0 : pageState.hasUnsavedChanges);

    $effect(() => {
        if (!readonly && !scope) pageState.$effect_persistDraft();
    });

    onMount(() => (readonly ? undefined : pageState.attachNavigationProtection(() => dirty)));

    function handleWindowKeydown(event: KeyboardEvent) {
        if (!readonly) pageState.handleWindowKeydown(event, save, dirty);
    }

    const save = () => (scope ? saveRunners() : handleSave());

    async function handleSave(): Promise<boolean> {
        if (!onSave || readonly) return false;
        // A failure throws through to pageState, which toasts it once.
        return pageState.handleSave(async () => {
            // Not a script every run would fail on; the editor says why too.
            const problem = scriptProblem(currentTask.script);
            if (problem) return { success: false, error: `Can't save: ${problem}` };
            // A service can't have schedules, and its Scheduling tab is hidden,
            // so the ones left from its task days go instead of failing the save.
            await onSave({ ...currentTask, taskSchedules: isServiceForm ? [] : schedules });
            // Sent: the saved secrets now hold it, and the baseline taken
            // next must not keep it, or the next save would send it again.
            pageState.form.secretPatch = {};
            return { success: true };
        });
    }

    let savingRunners = $state(false);
    async function saveRunners(): Promise<boolean> {
        if (!scope || !onSaveRunners || readonly || savingRunners) return false;
        const lines = scope.drafts.pending;
        const total = scope.copies.length;
        savingRunners = true;
        try {
            const problem = scope.drafts.edited
                .map((id) => scriptProblem(scope.drafts.value(id, "script")))
                .find(Boolean);
            if (problem) throw new Error(`Can't save: ${problem}`);
            const ids = scope.drafts.edited;
            await onSaveRunners(ids);
            // A reload prunes the saved edits, but a secret patch never equals
            // the saved value; the edits are saved, so drop them.
            scope.drafts.discard(ids);
            runnerForm.show(false);
            const what = lines.map(
                (l: PendingLine) => `${overrideLabel(l.key)} on ${runnerNames(l.runners, total)}`,
            );
            toast.success(`Saved ${what.join("; ")}.`, {
                action: changes
                    ? { label: "See Changes", onClick: () => (activeEditTab = "changes") }
                    : undefined,
            });
            return true;
        } catch (err) {
            toastFailure(err, "Failed to save changes");
            return false;
        } finally {
            savingRunners = false;
        }
    }

    function discardRunners() {
        scope?.drafts.discard();
        runnerForm.show(false);
    }

    let isRunningTask = $state(false);

    // Run now on an offline runner only queues the run; say so before, not after.
    let offlineConfirmOpen = $state(false);
    const runner = $derived(
        multi ? undefined : runners.find((r: TaskRunner) => r.id === task.runnerId),
    );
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
            if (canSave && dirty && !(await save())) return;
            // No success toast: onRunNow opens the new run's page.
            await onRunNow?.(task, inputValues);
        } catch (err) {
            toastFailure(err, "Failed to start the run");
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
        dirty={canSave && dirty}
        saving={pageState.isSaving}
        onSave={scope ? undefined : () => void handleSave()}
        onRunNow={onRunNow ? requestRunNow : undefined}
        runningNow={isRunningTask}
        {onSetEnabled}
        {onDelete}
        {onDuplicate}
        {onServiceControl}
        {serviceControlActions}
        {onRefreshServiceStatus}
        {runner}
        {runnerScope}
        bind:serviceInFlight
    />

    {#if onClearOverrides && fromToml && !trashed && task.overriddenFields.length > 0}
        <OverriddenFieldsBanner fields={task.overriddenFields} onClear={resetOverrides} />
    {/if}

    <TaskDetailTabs
        bind:activeTab={activeEditTab}
        {onTabChange}
        bind:liveLog
        showLive={isLongRunning && !isService && !multi}
        showRunner={multi}
        {isService}
        {isServiceForm}
        dirty={scope
            ? {
                  definition: scope.drafts.tabEdited("definition"),
                  scheduling: scope.drafts.tabEdited("scheduling"),
                  runtime: scope.drafts.tabEdited("runtime"),
              }
            : {
                  definition: pageState.getSectionDirty("definition"),
                  scheduling: pageState.getSectionDirty("scheduling") || isSchedulesDirty,
                  runtime: pageState.getSectionDirty("runtime"),
              }}
        {notifications}
        {changes}
        {liveRun}
        {liveFetchLogs}
        {onRunClick}
        {serviceStatus}
        {serviceStatusAvailable}
        {runnerOffline}
        serviceBusy={!!serviceInFlight}
        {runHref}
        runs={runs ?? []}
        {runPages}
        {runsLoading}
        {runsInitialQuery}
        {onRunsQueryChange}
        {onRunsBulk}
        {runsBulkOps}
        runStats={runStats.items}
        runsEmptyHint={runStats.emptyHint}
        loaded={pageState.loaded}
        bind:form={pageState.form}
        bind:schedules
        {task}
        {runners}
        {readonly}
        {triggers}
        {triggerTargets}
        {onSearchTriggerTargets}
        onTriggersChange={trashed ? undefined : onTriggersChange}
        {secretsBlockedReason}
    />

    {#if scope && canSave}
        <TaskSaveBar
            {scope}
            saving={savingRunners}
            onSave={() => void saveRunners()}
            onDiscard={discardRunners}
        />
    {/if}
</PageContainer>

<QueueRunDialog
    bind:open={offlineConfirmOpen}
    title="{task.runnerId} is offline"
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
