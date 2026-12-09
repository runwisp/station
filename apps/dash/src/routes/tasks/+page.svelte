<script lang="ts">
    import { can, canSomeTasks, missingToConnectRunner } from "#lib/auth/permissions.js";
    import { goto } from "$app/navigation";
    import { apiClient, dispatchTask } from "#lib/api/client.js";
    import { errorMessage, toastError, unwrap, unwrapVoid } from "#lib/api/errors.js";
    import { liveRefresh } from "#lib/live-refresh.js";
    import { ErrorState } from "@runwisp/ui";
    import { toast } from "@runwisp/ui/utils/toast.svelte.js";
    import { taskRef } from "@runwisp/station-common";
    import { untrack } from "svelte";
    import { CursorPages, TasksListPage, type TaskRow } from "@runwisp/station-ui";
    import { sameTableQuery, writeTableQuery, type TableQuery } from "#lib/table-state.js";
    import { LIST_DEFAULTS, fetchTaskList } from "#lib/list-pages.js";
    import RequireOrg from "#lib/components/RequireOrg.svelte";
    import type { PageData } from "./$types";

    let { data }: { data: PageData } = $props();
    let user = $derived(data.user);
    let perms = $derived(user?.permissions ?? []);
    let canCreate = $derived(can(perms, "tasks.manage.create"));
    // Offered when some grant allows it; the station refuses the other tasks.
    let canEdit = $derived(canSomeTasks(perms, "tasks.manage.edit"));
    let canDelete = $derived(canSomeTasks(perms, "tasks.manage.delete"));
    let canStart = $derived(canSomeTasks(perms, "tasks.run.start"));
    let canConnectRunner = $derived(!missingToConnectRunner(perms));

    let tasks = $state<TaskRow[]>([]);
    let hasRunners = $state(true);
    let removedCount = $state(0);
    let showRemoved = $state(untrack(() => data.showRemoved));
    // The trash view the rows on screen are for (see the effect below).
    let shownRemoved = untrack(() => data.showRemoved);
    // Seeded from the URL by the load, so a shared/reloaded link restores
    // the exact view.
    let query = $derived<TableQuery>(data.query);
    const pages = new CursorPages();
    let loading = $state(true);
    // A failed first load must not fall through to the "connect a runner"
    // empty state; later reloads keep the table and only toast.
    let loaded = false;
    let loadError = $state<string | null>(null);
    // The query of the rows on screen, so the refetch effect below skips
    // what the load already brought.
    let shownKey = "";
    const keyOf = () => JSON.stringify([query, pages.after, showRemoved]);

    // Adopt the load's first page before it renders.
    $effect.pre(() => {
        const { list, loadError: error } = data;
        untrack(() => {
            loadError = error;
            loaded = !!list;
            loading = false;
            pages.restore(data.cursors);
            showRemoved = data.showRemoved;
            shownRemoved = showRemoved;
            tasks = list?.tasks ?? [];
            if (list) {
                pages.settle(list, list.tasks.length);
                removedCount = list.removedCount;
                hasRunners = list.hasRunners;
            }
            shownKey = keyOf();
        });
    });

    // background: a quiet refetch (live refresh) that keeps the rows on
    // screen and only reports a failure while nothing has loaded yet. Only the
    // newest request lands, so an older one finishing late can't roll it back.
    let loadSeq = 0;
    async function loadData(background = false) {
        if (!user?.activeOrgId) return;
        const orgId = user.activeOrgId;
        const seq = ++loadSeq;
        if (!background) loading = true;
        try {
            const res = await fetchTaskList(orgId, query, pages.after, showRemoved);
            if (seq !== loadSeq) return;
            tasks = res.tasks;
            pages.settle(res, tasks.length);
            removedCount = res.removedCount;
            hasRunners = res.hasRunners;
            loaded = true;
            loadError = null;
        } catch (err) {
            if (seq !== loadSeq) return;
            if (!loaded) loadError = errorMessage(err, "Failed to load tasks.");
            else if (!background) toastError(err, "Failed to load tasks.");
        } finally {
            if (seq === loadSeq) loading = false;
        }
    }

    async function searchRunners(q: string) {
        if (!user?.activeOrgId) return [];
        try {
            const res = unwrap(
                await apiClient.GET("/api/v1/orgs/{orgId}/runners", {
                    params: {
                        path: { orgId: user.activeOrgId },
                        query: { q: q || undefined, limit: 20 },
                    },
                }),
            );
            return res.runners.map((r) => ({ value: r.id, label: r.id }));
        } catch (err) {
            toastError(err, "Couldn't search the runners.");
            return [];
        }
    }

    function handleQueryChange(q: TableQuery) {
        if (sameTableQuery(q, query, LIST_DEFAULTS)) return;
        query = q;
        pages.reset();
    }
    // The filter, sort, page and trash view live in the URL, so back from a
    // task or a reload returns to them.
    $effect(() =>
        writeTableQuery(query, LIST_DEFAULTS, {
            after: pages.trail,
            removed: showRemoved ? "1" : "",
        }),
    );

    // Load the page on screen when the filter, sort, page or trash view
    // changes. A short wait folds a burst of keystrokes in the search box
    // into one request.
    $effect(() => {
        const key = keyOf();
        if (!user?.activeOrgId || key === shownKey) return;
        const t = setTimeout(() => {
            shownKey = key;
            untrack(() => loadData());
        }, 150);
        return () => clearTimeout(t);
    });
    // Toggling the trash view starts over from the first page; the first
    // run is skipped so it doesn't drop the loaded page's cursor.
    $effect(() => {
        if (showRemoved === shownRemoved) return;
        shownRemoved = showRemoved;
        untrack(() => pages.reset());
    });

    // Last runs, service states and runner presence change on their own.
    $effect(() => {
        if (user?.activeOrgId) return liveRefresh(() => loadData(true));
    });

    function handleNavigateCreate(runnerId?: string) {
        goto(runnerId ? `/tasks/new?runner=${encodeURIComponent(runnerId)}` : "/tasks/new");
    }

    function handleNavigateEdit(task: TaskRow) {
        goto(`/tasks/${task.id}`);
    }

    async function handleDelete(ids: string[]) {
        if (!user?.activeOrgId) return;
        const orgId = user.activeOrgId;
        // unwrapVoid so any failed delete rejects instead of TasksListPage
        // toasting a false success.
        try {
            await Promise.all(
                ids.map(async (taskId) =>
                    unwrapVoid(
                        await apiClient.DELETE("/api/v1/orgs/{orgId}/tasks/{taskId}", {
                            params: { path: { orgId, taskId } },
                        }),
                    ),
                ),
            );
        } catch (err) {
            toastError(
                err,
                ids.length === 1 ? "Couldn't delete the task." : "Couldn't delete the tasks.",
            );
            await loadData(true);
            throw err;
        }
        await loadData(true);
    }

    async function handleRunNow(task: TaskRow) {
        if (!user?.activeOrgId) return;
        // Its page asks for the parameter values first.
        if (task.hasParams) return goto(`/tasks/${task.id}?run=1`);
        try {
            const runId = await dispatchTask(user.activeOrgId, task.runnerId, task.id);
            // Awaited so the row stays on "Starting…" until the run opens.
            await goto(`/tasks/${task.id}/runs/${runId}`);
        } catch (err) {
            toastError(err, "Couldn't start the run.");
            throw err;
        }
    }

    // Starts one run per task and stays on the list; reports its own outcome.
    async function handleRunMany(list: TaskRow[]) {
        if (!user?.activeOrgId) return;
        const orgId = user.activeOrgId;
        const results = await Promise.allSettled(
            list.map((t) => dispatchTask(orgId, t.runnerId, t.id)),
        );
        let started = 0;
        let queued = false;
        const failures: string[] = [];
        list.forEach((t, i) => {
            const r = results[i];
            if (r.status === "fulfilled") {
                started++;
                queued ||= t.runnerOnline === false;
            } else {
                failures.push(`${taskRef(t.runnerId, t.displayName)} (${errorMessage(r.reason)})`);
            }
        });
        if (started > 0) {
            toast.success(
                `Started ${started} run${started === 1 ? "" : "s"}` +
                    (queued ? ". Runs for offline runners are queued until they reconnect." : ""),
            );
        }
        if (failures.length > 0) toast.warning(`Couldn't start ${failures.join(", ")}.`);
        await loadData(true);
    }
</script>

<RequireOrg {user}>
    {#if loadError}
        <div class="p-8">
            <ErrorState
                title="Couldn't load tasks"
                message={loadError}
                onRetry={() => loadData()}
            />
        </div>
    {:else}
        <TasksListPage
            {tasks}
            {loading}
            {searchRunners}
            {hasRunners}
            {pages}
            {removedCount}
            bind:showRemoved
            onCreate={canCreate ? handleNavigateCreate : undefined}
            {canConnectRunner}
            {canEdit}
            onEdit={handleNavigateEdit}
            onDuplicate={canCreate ? (t: TaskRow) => goto(`/tasks/new?from=${t.id}`) : undefined}
            onDelete={canDelete ? handleDelete : undefined}
            onRunNow={canStart ? handleRunNow : undefined}
            onRunMany={canStart ? handleRunMany : undefined}
            initialQuery={data.query}
            onQueryChange={handleQueryChange}
        />
    {/if}
</RequireOrg>
