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
            pages.restore(data.cursors);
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
        query = q;
        pages.reset();
    }
    // The filter, sort and page live in the URL, so back from a runner or a
    // reload returns to them.
    $effect(() => writeTableQuery(query, LIST_DEFAULTS, { after: pages.trail }));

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

    function handleNavigateEdit(runner: Runner) {
        goto(`/runners/${runner.id}`);
    }

    async function handleDelete(ids: string[]) {
        if (!user?.activeOrgId) return;
        const orgId = user.activeOrgId;
        // Reload even when one delete fails: the others went through and must
        // disappear from the list.
        try {
            await Promise.all(
                ids.map(async (runnerId) =>
                    unwrapVoid(
                        await apiClient.DELETE("/api/v1/orgs/{orgId}/runners/{runnerId}", {
                            params: { path: { orgId, runnerId } },
                        }),
                    ),
                ),
            );
            toast.success(ids.length === 1 ? `Runner ${ids[0]} deleted.` : "Runners deleted.");
        } catch (err) {
            toastError(
                err,
                ids.length === 1 ? `Couldn't delete runner ${ids[0]}.` : "Couldn't delete runners.",
            );
        } finally {
            await loadData();
        }
    }

    // Settled one by one: the runners that went through stay changed and are
    // reported alongside the ones that didn't.
    async function handleSetEnabled(ids: string[], enabled: boolean) {
        if (!user?.activeOrgId) return;
        const orgId = user.activeOrgId;
        const verb = enabled ? "enable" : "disable";
        const results = await Promise.allSettled(
            ids.map(async (runnerId) =>
                unwrapVoid(
                    await apiClient.PATCH("/api/v1/orgs/{orgId}/runners/{runnerId}", {
                        params: { path: { orgId, runnerId } },
                        body: { enabled },
                    }),
                ),
            ),
        );
        const failed = results.filter((r) => r.status === "rejected");
        if (failed.length === 0) {
            toast.success(ids.length === 1 ? `Runner ${ids[0]} ${verb}d.` : `Runners ${verb}d.`);
        } else {
            toastError(
                failed[0].reason,
                `Couldn't ${verb} ${failed.length} of ${ids.length} runners.`,
            );
        }
        await loadData();
    }

    // A new token per runner; with revokeOld the station revokes its other
    // tokens once the new one is stored, so a failure never loses it.
    async function handleRotateTokens(ids: string[], revokeOld: boolean) {
        if (!user?.activeOrgId) return [];
        const orgId = user.activeOrgId;
        const results = await Promise.allSettled(
            ids.map(async (runnerId) => {
                const minted = unwrap(
                    await apiClient.POST("/api/v1/orgs/{orgId}/runners/{runnerId}/tokens", {
                        params: { path: { orgId, runnerId } },
                        body: { revokeOthers: revokeOld || undefined },
                    }),
                );
                return { runnerId, token: minted.token };
            }),
        );
        const rotated = results.flatMap((r) => (r.status === "fulfilled" ? [r.value] : []));
        const failed = results.filter((r) => r.status === "rejected");
        if (failed.length > 0) {
            toastError(
                failed[0].reason,
                `Couldn't mint a token for ${failed.length} of ${ids.length} runners.`,
            );
        }
        await loadData();
        return rotated;
    }

    async function handleToggle(runner: Runner) {
        if (!user?.activeOrgId) return;
        const verb = runner.enabled ? "disable" : "enable";
        try {
            unwrapVoid(
                await apiClient.PATCH("/api/v1/orgs/{orgId}/runners/{runnerId}", {
                    params: { path: { orgId: user.activeOrgId, runnerId: runner.id } },
                    body: { enabled: !runner.enabled },
                }),
            );
            toast.success(`Runner ${runner.id} ${verb}d.`);
        } catch (err) {
            toastError(err, `Couldn't ${verb} runner ${runner.id}.`);
            return;
        }
        await loadData();
    }
</script>

<RequireOrg {user}>
    {#if loadError}
        <div class="p-8">
            <ErrorState
                title="Couldn't load runners"
                message={loadError}
                onRetry={() => loadData()}
            />
        </div>
    {:else}
        <RunnersListPage
            {runners}
            {pages}
            {loading}
            onCreate={canConnect ? handleNavigateCreate : undefined}
            {canEdit}
            onEdit={handleNavigateEdit}
            onDelete={canDelete ? handleDelete : undefined}
            onToggle={canEdit ? handleToggle : undefined}
            onSetEnabled={canEdit ? handleSetEnabled : undefined}
            onRotateTokens={canManageTokens ? handleRotateTokens : undefined}
            initialQuery={data.query}
            onQueryChange={handleQueryChange}
        />
    {/if}
</RequireOrg>
