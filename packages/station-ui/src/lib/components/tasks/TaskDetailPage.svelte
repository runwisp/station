<script lang="ts">
    import { toastFailure } from "../../utils/toast-failure.js";
    import { onMount, untrack } from "svelte";
    import { isLongRunningTask } from "@runwisp/station-common";
    import { PageContainer, AlertDialog } from "@runwisp/ui";

    import TaskDetailTabs from "./TaskDetailTabs.svelte";
    import TaskDetailHeader from "./TaskDetailHeader.svelte";
    import RunParamsDialog from "./RunParamsDialog.svelte";
    import { taskParams } from "./params.js";
    import { formProblem } from "./form-problem.js";
    import { patchSince } from "./env-rows.js";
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
        runHistory,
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
        resources,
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
        const keys = fields.length > 0 ? [...fields] : [...task.overriddenFields];
        // The server resets the parameters along with the script they came with.
        if (keys.includes("script")) keys.push("inputDefinition", "inputValues");
        await onClearOverrides(fields);
        adoptFields(keys);
    }

    // The form has its own name for the parameters' values.
    const formKeys = (keys: string[]) =>
        keys.map((k) => (k === "inputValues" ? "defaultInput" : k));

    function adoptFields(keys: string[]) {
        const saved = savedSchedules();
        pageState.adoptFields(task, formKeys(keys));
        if (!keys.includes("schedules")) baselineSchedules(saved);
    }

    // The schedules sit in the form's baseline, which each load takes from the
    // ones on screen; when those hold unsaved edits, put the saved ones back.
    const savedSchedules = (): string => JSON.parse(pageState.baselineSnapshot).schedules;
    function baselineSchedules(saved: string) {
        const baseline = JSON.parse(pageState.baselineSnapshot);
        pageState.baselineSnapshot = JSON.stringify({ ...baseline, schedules: saved });
    }

    /**
     * Shows the fields a restored version changed, once the task and its
     * copies are loaded again; the other unsaved edits stay.
     */
    export function adoptRestored(keys: string[]) {
        if (!scope) return adoptFields(keys);
        scope.drafts.discardFields(scope.selected, formKeys(keys));
        runnerForm.show(false);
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
            ...(resources ? ["resources"] : []),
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
        return createTaskSchedulesSnapshot(schedules) !== savedSchedules();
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
        const sentSchedules = createTaskSchedulesSnapshot(schedules);
        let nowSaved = sentSchedules;
        // A failure throws through to pageState, which toasts it once.
        const ok = await pageState.handleSave(async () => {
            // Not a script every run would fail on; the editor says why too.
            const problem =
                scriptProblem(currentTask.script) || formProblem(currentTask, schedules);
            if (problem) throw new Error(`Can't save: ${problem}`);
            const sent = $state.snapshot(pageState.form) as TaskForm;
            const fresh = await onSave(
                // A service can't have schedules, and its Scheduling tab is hidden,
                // so the ones left from its task days go instead of failing the save.
                { ...currentTask, taskSchedules: isServiceForm ? [] : schedules },
                {
                    ...task,
                    ...pageState.savedForm,
                    taskSchedules: JSON.parse(savedSchedules()),
                },
            );
            // Sent: the saved secrets now hold it, so the next save must not
            // send it again.
            pageState.form.secretPatch = patchSince(sent.secretPatch, pageState.form.secretPatch);
            if (fresh) {
                nowSaved = createTaskSchedulesSnapshot(fresh.schedules);
                // Unless edited while the save ran.
                if (createTaskSchedulesSnapshot(schedules) === sentSchedules)
                    schedules = fresh.schedules;
            }
            return fresh?.task ?? { ...task, ...sent };
        });
        if (ok) baselineSchedules(nowSaved);
        return ok;
    }

    let savingRunners = $state(false);
    async function saveRunners(): Promise<boolean> {
        if (!scope || !onSaveRunners || readonly || savingRunners) return false;
        const lines = scope.drafts.pending;
        const total = scope.copies.length;
        savingRunners = true;
        try {
            // The form on screen first: only it holds variables that can't be saved.
            const problem = [
                { ...pageState.form, schedules },
                ...scope.drafts.edited.map((id) => scope.drafts.form(id)),
            ]
                .map((f) => scriptProblem(f.script) || formProblem(f, f.schedules))
                .find(Boolean);
            if (problem) throw new Error(`Can't save: ${problem}`);
            const sent = $state.snapshot(scope.drafts.edits);
            await onSaveRunners(Object.keys(sent).sort());
            // A reload prunes the saved edits, but a secret patch never equals
            // the saved value; the sent edits are saved, so drop them.
            scope.drafts.settle(sent);
            runnerForm.show(false);
            const what = lines.map(
                (l: PendingLine) => `${overrideLabel(l.key)} on ${runnerNames(l.runners, total)}`,
            );
            toast.success(`Saved ${what.join("; ")}.`, {
                action: changes
                    ? { label: "See changes", onClick: () => (activeEditTab = "changes") }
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

    const runner = $derived(
        multi ? undefined : runners.find((r: TaskRunner) => r.id === task.runnerId),
    );
    const runnerOffline = $derived(runner?.online === false);
    const serviceState = $derived(
        serviceListState(serviceStatusAvailable ? serviceStatus : null, runnerOffline),
    );

    // A task with parameters asks for their values first, if the viewer may set them.
    let paramsOpen = $state(false);

    /** Run now as the header's button does: parameters first, if it has any. */
    export function requestRunNow() {
        if (canChooseInputs && taskParams(currentTask).length > 0) paramsOpen = true;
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
        {resources}
        {liveRun}
        {liveFetchLogs}
        {onRunClick}
        {serviceStatus}
        {serviceStatusAvailable}
        {runnerOffline}
        serviceBusy={!!serviceInFlight}
        {runHref}
        {runHistory}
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

<!-- The edited parameters: Run saves them first. -->
<RunParamsDialog
    bind:open={paramsOpen}
    task={currentTask}
    offline={runnerOffline}
    onRun={handleRunNow}
/>

<AlertDialog
    bind:open={pageState.editController.leaveGuardModalOpen}
    title="Leave with unsaved changes?"
    description="You have unsaved task edits. If you leave now, those changes will be lost."
    confirmLabel="Leave without saving"
    cancelLabel="Stay"
    onConfirm={() => pageState.editController.confirmLeaveNavigation()}
    onCancel={() => pageState.editController.cancelLeaveNavigation()}
/>
