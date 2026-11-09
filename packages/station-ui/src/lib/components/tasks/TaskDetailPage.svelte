<script lang="ts">
    import type { CursorPages } from "../../utils/cursor-pages.svelte.js";
    import { onMount, untrack } from "svelte";
    import { alreadyReported, isLongRunningTask } from "@runwisp/station-common";
    import { Tabs, Card, PageContainer, AlertDialog, TickingNow } from "@runwisp/ui";

    import RunHistory from "./RunHistory.svelte";
    import TaskLiveLog from "./TaskLiveLog.svelte";
    import TaskEditTab from "./TaskEditTab.svelte";
    import ServiceStatusPanel from "./ServiceStatusPanel.svelte";
    import TaskDetailHeader from "./TaskDetailHeader.svelte";
    import { nextScheduledRun, zonedClock } from "./next-run.js";
    import { serviceListState } from "./status-display.js";
    import OverriddenFieldsBanner from "./OverriddenFieldsBanner.svelte";
    import { setTaskOverrides } from "./overrides.js";

    import {
        CalendarClock,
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
        onDelete,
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
        onRunNow?: (task: Task) => Promise<void>;
        onDelete?: (id: string) => Promise<void>;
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

