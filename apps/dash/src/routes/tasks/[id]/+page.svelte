<script lang="ts">
    import { pageTitle } from "#lib/page-title.svelte.js";
    import { taskRef } from "@runwisp/station-common";
    import { allowedBulkOps, allowedServiceActions, can, canTask } from "#lib/auth/permissions.js";
    import { goto } from "$app/navigation";
    import { page } from "$app/state";
    import {
        apiClient,
        dispatchTask,
        controlService,
        clearTaskOverrides,
    } from "#lib/api/client.js";
    import { watchServiceStatus } from "#lib/service-status.js";
    import { ApiError, errorMessage, toastError, unwrap, unwrapVoid } from "#lib/api/errors.js";
    import { getTaskRunner } from "#lib/api/runners.js";
    import { fetchTaskDetail, toTriggers } from "#lib/task-detail.js";
    import { liveRefresh } from "#lib/live-refresh.js";
    import { ErrorState, LinkButton } from "@runwisp/ui";
    import {
        CLEARABLE,
        serializeSchedules,
        serializeTaskPayload,
        toTaskRun,
    } from "#lib/api/mappers.js";
    import { isLongRunningTask, isTerminalExecStatus } from "@runwisp/station-common";
    import { createRunLogStreaming } from "#lib/log-streaming.js";
    import { parseJsonRecord, parseJsonStringRecord } from "#lib/utils.js";
    import {
        CursorPages,
        TaskDetailPage,
        type Task,
        type TaskRunner,
        type TaskRun,
        type TaskSchedule,
        type TaskTrigger,
        type RunQuery,
        type RunBulkOp,
        type ServiceStatus,
        type ServiceControlAction,
    } from "@runwisp/station-ui";
    import { runBulk, runListParams, sameRunQuery, writeRunQuery } from "#lib/run-query.js";
    import { untrack } from "svelte";
    import type { PageData } from "./$types";

    let { data }: { data: PageData } = $props();
    let user = $derived(data.user);
    let perms = $derived(user?.permissions ?? []);
    // Checks on this task, so a grant scoped to it or its runner counts.
    let allowed = $derived((p: string) => canTask(perms, p, task?.id, task?.runnerId));
    let canEdit = $derived(allowed("tasks.manage.edit"));
    let canDelete = $derived(allowed("tasks.manage.delete"));
    let canStart = $derived(allowed("tasks.run.start"));
    let bulkOps = $derived(allowedBulkOps(allowed));
    let canReadRunners = $derived(can(user?.permissions ?? [], "runners.read"));
    let taskId = $derived(page.params.id);

    let task = $state<Task | null>(null);
    // The open tab lives in ?tab= so back from a run, or a reload, returns to it.
    function setTab(id: string) {
        const url = new URL(page.url.href);
        url.searchParams.set("tab", id);
        void goto(url, { replace: true, reset: false });
    }
    $effect(() => {
        pageTitle.detail = task ? taskRef(task.runnerId, task.displayName) : "";
    });
    // Set when the first load fails, so the page shows why instead of
    // "Loading task…" forever (bad link, deleted task, no access).
    let loadError = $state<string | null>(null);
    let runners = $state<TaskRunner[]>([]);
    let schedules = $state<TaskSchedule[]>([]);
    let triggers = $state<TaskTrigger[]>([]);
    let triggerTargets = $state<{ id: string; name: string }[]>([]);
    let runs = $state<TaskRun[]>([]);
    const runPages = new CursorPages();
    let runsLoading = $state(false);
    let taskDetailPage = $state<ReturnType<typeof TaskDetailPage> | undefined>();

    let serviceStatus = $state<ServiceStatus | null>(null);
    let serviceStatusAvailable = $state(false);
    const isService = $derived(task?.kind === "service");

    // Seeded from the URL by the load, so a shared/reloaded link restores
    // the exact view.
    let runsQuery = $derived<RunQuery>(data.runsQuery);
    // The query and cursor of the runs on screen, so the refetch effect
    // below skips what the load already brought.
    let runsKey = "";
    // Bumped per runs request (and per task adopted); only the newest lands.
    let runsSeq = 0;
    const runsKeyOf = () => JSON.stringify([taskId, runsQuery, runPages.after]);

    // Adopt each load (this task, or another one the page navigated to)
    // before it renders; the page edits these copies from then on.
    $effect.pre(() => {
        const { detail, loadError: error, runsPage } = data;
        untrack(() => {
            loadError = error;
            task = detail?.task ?? null;
            schedules = detail?.schedules ?? [];
            triggers = detail?.triggers ?? [];
            runners = detail?.runners ?? [];
            runPages.reset();
            runsSeq++; // drop the previous task's runs still in flight
            runs = runsPage?.runs ?? [];
            if (runsPage) runPages.settle(runsPage);
            // A list the load couldn't fetch is fetched (and explained) again.
            runsKey = runsPage ? runsKeyOf() : "";
        });
    });

    const isLongRunning = $derived(isLongRunningTask(task?.restartPolicy, task?.concurrencyLimit));

    const liveRun = $derived(
        isLongRunning
            ? (runs.find(
                  (e) =>
                      e.status === "running" || e.status === "pending" || e.status === "stopping",
              ) ?? null)
            : null,
    );

    const { manager: liveStreamManager, fetchLogs: liveFetchLogs } = createRunLogStreaming({
        onNewLines(slice) {
            taskDetailPage?.onStream(slice);
        },
        onReset() {
            taskDetailPage?.reset();
        },
        onFinished() {
            void loadRuns();
        },
        isStillActive: () => !!liveRun && !isTerminalExecStatus(liveRun.status),
    });

    $effect(() => {
        const exec = liveRun;
        const orgId = user?.activeOrgId;
        if (exec && orgId && !isTerminalExecStatus(exec.status)) {
            liveStreamManager.start(orgId, exec.runnerId, exec.id);
        } else {
            liveStreamManager.stop();
        }
        return () => liveStreamManager.stop();
    });

    // Reloads the task after an edit, or after a failed load (Retry).
    // keepSchedules: the server's schedules didn't change, so keep the bound
    // copy and the user's unsaved edits in it.
    async function loadTask(keepSchedules = false) {
        if (!user?.activeOrgId || !taskId) return;
        const id = taskId;
        try {
            const res = await fetchTaskDetail(user.activeOrgId, id, canReadRunners);
            // Navigated to another task meanwhile: this one isn't on screen.
            if (taskId !== id) return;
            task = res.task;
            if (!keepSchedules) schedules = res.schedules;
            triggers = res.triggers;
            runners = res.runners;
            loadError = null;
        } catch (err) {
            if (taskId !== id) return;
            if (task) toastError(err, "Failed to refresh the task.");
            else loadError = errorMessage(err, "This task couldn't be loaded.");
        }
    }

