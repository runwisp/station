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
    import { ApiError, errorMessage, toastError, unwrap } from "#lib/api/errors.js";
    import { getTaskRunner } from "#lib/api/runners.js";
    import { fetchTaskDetail, searchTaskTargets } from "#lib/task-detail.js";
    import { TaskCopiesState } from "#lib/task-copies.svelte.js";
    import { untilListed } from "#lib/start-runs.js";
    import {
        deleteTask,
        saveTask,
        saveTaskOnRunners,
        saveTriggers,
        saveTriggersOnRunners,
        setEnabledOnRunners,
        setTaskEnabled,
    } from "#lib/task-edit.js";
    import { fetchRunHealth } from "#lib/api/run-health.js";
    import { liveRefresh } from "#lib/live-refresh.js";
    import { ErrorState, LinkButton } from "@runwisp/ui";
    import { toTaskRun } from "#lib/api/mappers.js";
    import { isLongRunningTask, isTerminalExecStatus } from "@runwisp/station-common";
    import { createRunLogStreaming } from "#lib/log-streaming.js";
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
        type RunHealth,
        type ServiceStatus,
        type ServiceControlAction,
    } from "@runwisp/station-ui";
    import { runBulk, runListParams, sameRunQuery, writeRunQuery } from "#lib/run-query.js";
    import { untrack } from "svelte";
    import type { PageData } from "./$types";
    import EntityNotifications from "#lib/notifications/EntityNotifications.svelte";
    import { canReadAudit } from "#lib/audit.js";
    import RecentChanges from "#lib/components/RecentChanges.svelte";

    let { data }: { data: PageData } = $props();
    let user = $derived(data.user);
    let perms = $derived(user?.permissions ?? []);
    // Checks on this task, so a grant scoped to it or its runner counts.
    let allowed = $derived((p: string) => canTask(perms, p, task?.id, task?.runnerId));
    let canCreate = $derived(can(perms, "tasks.manage.create"));
    let canChooseInputs = $derived(allowed("tasks.run.inputs"));
    let bulkOps = $derived(allowedBulkOps(allowed));
    let canReadRunners = $derived(can(user?.permissions ?? [], "runners.read"));
    let canReadNotifications = $derived(can(user?.permissions ?? [], "notifications.read"));
    let canManageRules = $derived(can(user?.permissions ?? [], "notifications.manage.rules"));
    let taskId = $derived(page.params.id);
    // ?runners=all: the task on all its runners. The page shows the first
    // copy and every copy's runs; an edit applies to every copy.
    let allScope = $derived(page.url.searchParams.get("runners") === "all");
    const taskCopies = new TaskCopiesState(
        () => user?.activeOrgId,
        () => taskId,
    );
    let copies = $derived(taskCopies.value);
    let showAll = $derived(taskCopies.all(allScope));
    // In the All scope an edit needs every copy, as it applies to each; a run
    // or a delete acts on the copies that allow it.
    const may = (p: string, every = false) =>
        showAll ? taskCopies.may(perms, p, every) : allowed(p);
    let canEdit = $derived(may("tasks.manage.edit", true));
    let canDelete = $derived(may("tasks.manage.delete"));
    let canStart = $derived(may("tasks.run.start"));
    let allRunnerIds = $derived(copies?.copies.map((c) => c.runnerId) ?? []);
    let runnerScope = $derived(
        taskCopies.scope(
            allScope,
            canCreate ? () => goto(`/tasks/new?from=${taskId}&add=1`) : undefined,
        ),
    );

    let task = $state<Task | null>(null);
    // The open tab lives in ?tab= so back from a run, or a reload, returns to it.
    function setTab(id: string) {
        const url = new URL(page.url.href);
        url.searchParams.set("tab", id);
        void goto(url, { replace: true, reset: false });
    }
    $effect(() => {
        pageTitle.detail = task
            ? showAll
                ? task.displayName
                : taskRef(task.runnerId, task.displayName)
            : "";
    });
    // Run now on a list sends a task with parameters here (?run=1) to ask for
    // their values; start that flow once and drop the flag.
    $effect(() => {
        if (!taskDetailPage || !page.url.searchParams.has("run")) return;
        untrack(() => {
            if (canStart) taskDetailPage!.requestRunNow();
            const url = new URL(page.url.href);
            url.searchParams.delete("run");
            void goto(url, { replace: true, reset: false });
        });
    });
    // Set when the first load fails, so the page shows why instead of
    // "Loading task…" forever (bad link, deleted task, no access).
    let loadError = $state<string | null>(null);
    let runners = $state<TaskRunner[]>([]);
    let schedules = $state<TaskSchedule[]>([]);
    // The schedules as saved: what an All scope save compares the edit with.
    // Copied, as the page edits the bound list's items in place.
    let savedSchedules: TaskSchedule[] = [];
    function keepSaved(list: TaskSchedule[]) {
        savedSchedules = list.map((s) => ({ ...s }));
        return list;
    }
    let triggers = $state<TaskTrigger[]>([]);
    let triggerTargets = $state<{ id: string; name: string }[]>([]);
    let runs = $state<TaskRun[]>([]);
    const runPages = new CursorPages();
    let runsLoading = $state(false);
    let taskDetailPage = $state<ReturnType<typeof TaskDetailPage> | undefined>();

    let serviceStatus = $state<ServiceStatus | null>(null);
    let serviceStatusAvailable = $state(false);
    const isService = $derived(task?.kind === "service");

    // The line under the header: how this task's runs went lately.
    let health = $state<RunHealth | null>(null);
    async function loadHealth() {
        if (!user?.activeOrgId || !taskId || isService) return;
        const id = taskId;
        const h = await fetchRunHealth(user.activeOrgId, { taskId: id });
        if (taskId === id) health = h;
    }
    $effect(() => {
        void taskId;
        untrack(() => {
            health = null;
            void loadHealth();
        });
    });

    // Seeded from the URL by the load, so a shared/reloaded link restores
    // the exact view.
    let runsQuery = $derived<RunQuery>(data.runsQuery);
    // The query and cursor of the runs on screen, so the refetch effect
    // below skips what the load already brought.
    let runsKey = "";
    // Bumped per runs request (and per task adopted); only the newest lands.
    let runsSeq = 0;
    // In the All scope the copies decide the list, so their arrival loads it.
    const runsKeyOf = () =>
        JSON.stringify([taskId, runsQuery, runPages.after, showAll && copies?.copies]);

    // Adopt each load (this task, or another one the page navigated to)
    // before it renders; the page edits these copies from then on.
    $effect.pre(() => {
        const { detail, loadError: error, runsPage } = data;
        untrack(() => {
            loadError = error;
            task = detail?.task ?? null;
            schedules = keepSaved(detail?.schedules ?? []);
            triggers = detail?.triggers ?? [];
            runners = detail?.runners ?? [];
            runPages.restore(data.runsCursors);
            runsSeq++; // drop the previous task's runs still in flight
            runs = runsPage?.runs ?? [];
            if (runsPage) runPages.settle(runsPage);
            // A list the load couldn't fetch is fetched (and explained) again.
            runsKey = runsPage ? runsKeyOf() : "";
        });
    });

    const isLongRunning = $derived(isLongRunningTask(task?.restartPolicy, task?.concurrencyLimit));

    const liveRun = $derived(
        isLongRunning && !showAll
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
            if (!keepSchedules) schedules = keepSaved(res.schedules);
            triggers = res.triggers;
            runners = res.runners;
            loadError = null;
        } catch (err) {
            if (taskId !== id) return;
            if (task) toastError(err, "Failed to refresh the task.");
            else loadError = errorMessage(err, "This task couldn't be loaded.");
        }
    }

    // The trigger picker searches the org's tasks on the station, one short
    // page per query; only the newest answer lands.
    let targetSeq = 0;
    async function searchTriggerTargets(q: string) {
        if (!user?.activeOrgId || !task) return;
        const orgId = user.activeOrgId;
        const self = task.id;
        const seq = ++targetSeq;
        try {
            const found = await searchTaskTargets(orgId, q, self);
            if (seq === targetSeq) triggerTargets = found;
        } catch (err) {
            console.error("Failed to search tasks", err);
        }
    }

    // A quiet refresh of what changes on its own: runner presence and the last
    // run. It leaves the task form and schedules alone, so edits survive.
    async function refreshLive() {
        if (!user?.activeOrgId || !task) return;
        const orgId = user.activeOrgId;
        const { id, runnerId } = task;
        try {
            const [runnerRes, taskRes] = await Promise.all([
                canReadRunners ? getTaskRunner(orgId, runnerId).then((r) => [r]) : [],
                apiClient
                    .GET("/api/v1/orgs/{orgId}/tasks/{taskId}", {
                        params: { path: { orgId, taskId: id } },
                    })
                    .then(unwrap),
            ]);
            // Navigated to another task meanwhile: don't paint this one's
            // runner and last run onto it.
            if (task?.id !== id) return;
            runners = runnerRes;
            const t = taskRes.task.task;
            task.lastRunAt = t.lastRunAt ? new Date(t.lastRunAt) : null;
            task.lastRunStatus = t.lastRunStatus ?? null;
            task.lastRunId = t.lastRunId ?? null;
        } catch (err) {
            console.error("Failed to refresh the task", err);
        }
    }

    // background: a quiet refetch (live refresh) that keeps the rows and
    // stays silent on failure. Only the newest request lands, so a slow
    // refetch can't undo a filter change.
    async function loadRuns(background = false) {
        if (!user?.activeOrgId || !taskId) return;
        const orgId = user.activeOrgId;
        const seq = ++runsSeq;
        if (!background) runsLoading = true;
        try {
            const query = runListParams(runsQuery, runPages.after);
            const res = unwrap(
                showAll && copies
                    ? await apiClient.GET("/api/v1/orgs/{orgId}/runs", {
                          params: {
                              path: { orgId },
                              query: { ...query, taskId: copies.copies.map((c) => c.id) },
                          },
                      })
                    : await apiClient.GET("/api/v1/orgs/{orgId}/tasks/{taskId}/runs", {
                          params: { path: { orgId, taskId }, query },
                      }),
            );
            if (seq !== runsSeq) return;
            runs = res.runs.map(toTaskRun);
            runPages.settle(res);
        } catch (err) {
            // A missing task already gets the page-level error state.
            if (
                !background &&
                seq === runsSeq &&
                !(err instanceof ApiError && err.status === 404)
            ) {
                toastError(err, "Failed to load runs.");
            }
        } finally {
            if (seq === runsSeq) runsLoading = false;
        }
    }

    // Runs change status on their own; keep the Runs tab and the header's
    // runner and last-run state current while the page is open.
    $effect(() => {
        if (!user?.activeOrgId || !taskId) return;
        return liveRefresh(() => Promise.all([loadRuns(true), refreshLive(), loadHealth()]));
    });

    async function handleServiceControl(action: ServiceControlAction): Promise<boolean> {
        if (!user?.activeOrgId || !taskId) return false;
        const delivered = await controlService(user.activeOrgId, taskId, action);
        // The station stored the intent whether or not the runner took it;
        // mirror it so the "Manually stopped" badge and Stop button follow.
        if (task) task.desiredState = action === "stop" ? "stopped" : "running";
        return delivered;
    }

    // Reset overridden fields (empty = all) to their runwisp.toml value; the
    // server applies it at once, so reload to show the TOML values.
    async function handleClearOverrides(fields: string[]): Promise<void> {
        if (!user?.activeOrgId || !taskId) return;
        const resetsSchedules = (
            fields.length > 0 ? fields : (task?.overriddenFields ?? [])
        ).includes("schedules");
        await clearTaskOverrides(user.activeOrgId, taskId, fields);
        await loadTask(!resetsSchedules);
    }

    // Watch the service snapshot while viewing a service; torn down on
    // navigate-away or kind change.
    let refreshServiceStatus = $state<() => void>(() => {});
    $effect(() => {
        if (!isService || !user?.activeOrgId || !taskId) return;
        const watch = watchServiceStatus(user.activeOrgId, taskId, (status, available) => {
            serviceStatus = status;
            serviceStatusAvailable = available;
        });
        refreshServiceStatus = watch.refresh;
        return watch.stop;
    });

    // Refetch the runs when the filter, sort or page changes. runsKeyOf()
    // reads them all synchronously, which is what subscribes the effect.
    $effect(() => {
        const key = runsKeyOf();
        // Not behind the error page: Retry brings the task, then its runs.
        // The All scope waits for the copies, so it doesn't flash one runner's runs.
        if (!user?.activeOrgId || !task || key === runsKey || (allScope && !copies)) return;
        runsKey = key;
        void loadRuns();
    });

    function handleRunsQueryChange(query: RunQuery) {
        if (sameRunQuery(query, runsQuery)) return;
        runsQuery = query;
        runPages.reset();
    }
    // The runs filter, sort and page live in the URL, so back from a run or a
    // reload returns to them.
    $effect(() => writeRunQuery(runsQuery, runPages.trail));

    // Refetch after: delete/restore move rows across the live/deleted
    // filter, so whichever one is showing is the list that needs a refresh.
    async function handleRunsBulk(op: RunBulkOp, ids: string[]) {
        if (!user?.activeOrgId) return;
        await runBulk(user.activeOrgId, op, ids, () => loadRuns(true), runs);
    }

    // Each write reloads the copies too: what differs between them may change.
    async function handleSave(
        updatedTask: Task & { taskSchedules: TaskSchedule[] },
        forced: string[],
    ) {
        if (!user?.activeOrgId || !task) return;
        if (showAll) {
            const baseline = { ...task, taskSchedules: savedSchedules };
            await saveTaskOnRunners(
                user.activeOrgId,
                task.id,
                allRunnerIds,
                baseline,
                updatedTask,
                forced,
            );
        } else await saveTask(user.activeOrgId, task.id, updatedTask);
        await Promise.all([loadTask(), taskCopies.load()]);
    }

    async function handleSetEnabled(enabled: boolean) {
        if (!user?.activeOrgId || !task) return;
        if (showAll) await setEnabledOnRunners(user.activeOrgId, task.id, allRunnerIds, enabled);
        else await setTaskEnabled(user.activeOrgId, task.id, enabled);
        await Promise.all([loadTask(true), taskCopies.load()]);
    }

    async function handleTriggersChange(next: TaskTrigger[]) {
        if (!user?.activeOrgId || !task) return;
        if (showAll) await saveTriggersOnRunners(user.activeOrgId, task.id, allRunnerIds, next);
        else triggers = await saveTriggers(user.activeOrgId, task.id, next);
        await Promise.all([showAll && loadTask(true), taskCopies.load()]);
    }

    async function handleRunNow(t: Task, inputValues?: Record<string, string>) {
        const orgId = user?.activeOrgId;
        if (!orgId) return;
        if (showAll) {
            const ids = await taskCopies.startRuns(orgId, perms, t.displayName, inputValues);
            return untilListed(
                ids,
                () => loadRuns(true),
                () => runs,
            );
        }
        const runId = await dispatchTask(orgId, t.runnerId, t.id, inputValues);
        await goto(`/tasks/${t.id}/runs/${runId}`); // keeps Run now busy until it opens
    }

    async function handleDelete(id: string) {
        if (!user?.activeOrgId) return;
        if (showAll) await taskCopies.deleteAll(user.activeOrgId, perms);
        else await deleteTask(user.activeOrgId, id);
        goto("/tasks");
    }
</script>

{#if user && user.activeOrgId && task}
    <TaskDetailPage
        bind:this={taskDetailPage}
        initialTab={page.url.searchParams.get("tab") ?? undefined}
        onTabChange={setTab}
        {task}
        {runners}
        {runs}
        {runPages}
        {runsLoading}
        runsInitialQuery={data.runsQuery}
        onRunsQueryChange={handleRunsQueryChange}
        onRunsBulk={bulkOps.length > 0 ? handleRunsBulk : undefined}
        runsBulkOps={bulkOps}
        bind:schedules
        onSave={canEdit ? handleSave : undefined}
        onRunNow={canStart ? handleRunNow : undefined}
        {canChooseInputs}
        onDelete={canDelete ? handleDelete : undefined}
        onDuplicate={canCreate ? () => goto(`/tasks/new?from=${taskId}`) : undefined}
        onRunClick={(exec) => goto(`/tasks/${exec.taskId ?? taskId}/runs/${exec.id}`)}
        {liveRun}
        {liveFetchLogs}
        {serviceStatus}
        {serviceStatusAvailable}
        runHref={(runId: string) => `/tasks/${taskId}/runs/${runId}`}
        onServiceControl={showAll ? undefined : handleServiceControl}
        serviceControlActions={allowedServiceActions(allowed)}
        onRefreshServiceStatus={refreshServiceStatus}
        onClearOverrides={canEdit && !showAll ? handleClearOverrides : undefined}
        onSetEnabled={canEdit ? handleSetEnabled : undefined}
        {triggers}
        {triggerTargets}
        onSearchTriggerTargets={searchTriggerTargets}
        onTriggersChange={canEdit && !(showAll && copies?.differs.includes("triggers"))
            ? handleTriggersChange
            : undefined}
        notifications={canReadNotifications && !showAll ? notificationsTab : undefined}
        health={showAll ? null : health}
        changes={canReadAudit(user) && !showAll ? changesTab : undefined}
        {runnerScope}
    />
    {#snippet changesTab()}
        <RecentChanges orgId={user!.activeOrgId!} targetId={task!.id} />
    {/snippet}
    {#snippet notificationsTab()}
        <EntityNotifications
            orgId={user!.activeOrgId!}
            kind="task"
            id={task!.id}
            noun={task!.kind === "service" ? "service" : "task"}
            task={{ runnerId: task!.runnerId, name: task!.name }}
            canManage={canManageRules}
        />
    {/snippet}
{:else if loadError}
    <div class="p-8">
        <ErrorState title="Couldn't open this task" message={loadError} onRetry={() => loadTask()}>
            {#snippet actions()}
                <LinkButton variant="ghost" href="/tasks">Back to tasks</LinkButton>
            {/snippet}
        </ErrorState>
    </div>
{/if}
