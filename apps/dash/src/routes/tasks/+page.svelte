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
    let canDelete = $derived(canSomeTasks(perms, "tasks.manage.delete"));
    let canStart = $derived(canSomeTasks(perms, "tasks.run.start"));
    let canConnectRunner = $derived(!missingToConnectRunner(perms));

    let tasks = $state<TaskRow[]>([]);
    let hasRunners = $state(true);
    let removedCount = $state(0);
    let showRemoved = $state(false);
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
            pages.reset();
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
        writeTableQuery(q, LIST_DEFAULTS);
        query = q;
        pages.reset();
    }

