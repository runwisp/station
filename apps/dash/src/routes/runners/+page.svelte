<script lang="ts">
    import { canSomeRunners, missingToConnectRunner } from "#lib/auth/permissions.js";
    import { goto } from "$app/navigation";
    import { apiClient } from "#lib/api/client.js";
    import { errorMessage, toastError, unwrap, unwrapVoid } from "#lib/api/errors.js";
    import { liveRefresh } from "#lib/live-refresh.js";
    import { toast } from "@runwisp/ui/utils/toast.svelte.js";
    import { ErrorState } from "@runwisp/ui";
    import { untrack } from "svelte";
    import { CursorPages, RunnersListPage, type Runner } from "@runwisp/station-ui";
    import type { TableQuery } from "@runwisp/ui";
    import { sameTableQuery, writeTableQuery } from "#lib/table-state.js";
    import { LIST_DEFAULTS, fetchRunnerList } from "#lib/list-pages.js";
    import RequireOrg from "#lib/components/RequireOrg.svelte";
    import type { PageData } from "./$types";

    let { data }: { data: PageData } = $props();
    let user = $derived(data.user);
    let perms = $derived(user?.permissions ?? []);
    let canConnect = $derived(!missingToConnectRunner(perms));
    // Offered when some grant allows it; the station refuses the other runners.
    let canEdit = $derived(canSomeRunners(perms, "runners.manage.edit"));
    let canDelete = $derived(canSomeRunners(perms, "runners.manage.delete"));
    let canManageTokens = $derived(canSomeRunners(perms, "runners.manage.tokens"));

    let runners = $state<Runner[]>([]);
    // Seeded from the URL by the load, so a shared/reloaded link restores
    // the exact view.
    let query = $derived<TableQuery>(data.query);
    const pages = new CursorPages();
    let loading = $state(true);
    // A failed first load must not fall through to "No runners yet"; later
    // reloads keep the table and only toast.
    let loaded = false;
    let loadError = $state<string | null>(null);
    let refreshing = $state(false);
    // The query of the rows on screen, so the refetch effect below skips
    // what the load already brought.
    let shownKey = "";
    const keyOf = () => JSON.stringify([query, pages.after]);

    // Adopt the load's first page before it renders.
    $effect.pre(() => {
        const { list, loadError: error } = data;
        untrack(() => {
            loadError = error;
            loaded = !!list;
            loading = false;
            pages.reset();
            runners = list?.runners ?? [];
            if (list) pages.settle(list, list.runners.length);
            shownKey = keyOf();
        });
    });

    // Only the newest load may write: a background refresh that started
    // before a delete must not bring the deleted runner back.
    let loadSeq = 0;

    // background: a quiet live refresh; a failure keeps the rows and stays silent.
    async function loadData(background = false) {
        if (!user?.activeOrgId || (background && refreshing)) return;
        const orgId = user.activeOrgId;
        const seq = ++loadSeq;
        refreshing = true;
        try {
            const res = await fetchRunnerList(orgId, query, pages.after);
            if (seq !== loadSeq) return;
            runners = res.runners;
            pages.settle(res, runners.length);
            loaded = true;
            loadError = null;
        } catch (err) {
            if (seq !== loadSeq) return;
            if (!loaded) loadError = errorMessage(err, "Failed to load runners.");
            else if (!background) toastError(err, "Failed to load runners.");
        } finally {
            if (seq === loadSeq) {
                loading = false;
                refreshing = false;
            }
        }
    }

    function handleQueryChange(q: TableQuery) {
        if (sameTableQuery(q, query, LIST_DEFAULTS)) return;
        writeTableQuery(q, LIST_DEFAULTS);
        query = q;
        pages.reset();
    }

    // Load the page on screen when the filter or page changes. A short wait
    // folds a burst of keystrokes in the search box into one request.
    $effect(() => {
        const key = keyOf();
        if (!user?.activeOrgId || key === shownKey) return;
        const t = setTimeout(() => {
            shownKey = key;
            untrack(() => loadData());
        }, 150);
        return () => clearTimeout(t);
    });
    // Runners come and go on their own; keep Online/Offline current.
    $effect(() => {
        if (!user?.activeOrgId) return;
        return liveRefresh(() => loadData(true));
    });

    function handleNavigateCreate() {
        goto("/runners/connect");
    }

