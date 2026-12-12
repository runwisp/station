<script lang="ts">
    import { can, canSomeTasks, missingToConnectRunner } from "#lib/auth/permissions.js";
    import { goto } from "$app/navigation";
    import { apiClient, dispatchTask } from "#lib/api/client.js";
    import { toastError, unwrap, unwrapVoid } from "#lib/api/errors.js";
    import { liveRefresh } from "#lib/live-refresh.js";
    import { ErrorState } from "@runwisp/ui";
    import { startRuns } from "#lib/start-runs.js";
    import { untrack } from "svelte";
    import { TasksListPage, type TaskRow } from "@runwisp/station-ui";
    import { sameTableQuery, writeTableQuery, type TableQuery } from "#lib/table-state.js";
    import { LIST_DEFAULTS, fetchTaskList } from "#lib/list-pages.js";
    import { PagedList } from "#lib/paged-list.svelte.js";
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

    let showRemoved = $state(untrack(() => data.showRemoved));
    // The trash view the rows on screen are for (see the effect below).
    let shownRemoved = untrack(() => data.showRemoved);
    // Seeded from the URL by the load, so a shared/reloaded link restores
    // the exact view.
    let query = $derived<TableQuery>(data.query);
    const list = new PagedList(
        (after) =>
            user?.activeOrgId
                ? fetchTaskList(user.activeOrgId, query, after, showRemoved)
                : undefined,
        () => [query, showRemoved],
        (p) => p.tasks,
        "Failed to load tasks.",
    );
    let tasks = $derived(list.page?.tasks ?? []);
    let hasRunners = $derived(list.page?.hasRunners ?? true);
    let removedCount = $derived(list.page?.removedCount ?? 0);
    const pages = list.pages;
    const loadData = (background = false) => list.load(background);

    // Adopt the load's first page before it renders.
    $effect.pre(() => {
        const { list: page, loadError, cursors } = data;
        untrack(() => {
            showRemoved = data.showRemoved;
            shownRemoved = showRemoved;
            list.adopt(page, loadError, cursors);
        });
    });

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
    $effect(() => list.refetch(!!user?.activeOrgId, 150));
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
        goto(task.copies ? `/tasks/${task.id}?runners=all` : `/tasks/${task.id}`);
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
        await startRuns(user.activeOrgId, list);
        await loadData(true);
    }
</script>

<RequireOrg {user}>
    {#if list.error}
        <div class="p-8">
            <ErrorState
                title="Couldn't load tasks"
                message={list.error}
                onRetry={() => loadData()}
            />
        </div>
    {:else}
        <TasksListPage
            {tasks}
            loading={list.loading}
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
