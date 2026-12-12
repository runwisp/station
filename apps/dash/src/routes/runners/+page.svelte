<script lang="ts">
    import { canSomeRunners, missingToConnectRunner } from "#lib/auth/permissions.js";
    import { goto } from "$app/navigation";
    import { apiClient } from "#lib/api/client.js";
    import { toastError, unwrap, unwrapVoid } from "#lib/api/errors.js";
    import { liveRefresh } from "#lib/live-refresh.js";
    import { toast } from "@runwisp/ui/utils/toast.svelte.js";
    import { ErrorState } from "@runwisp/ui";
    import { untrack } from "svelte";
    import { RunnersListPage, type Runner } from "@runwisp/station-ui";
    import type { TableQuery } from "@runwisp/ui";
    import { sameTableQuery, writeTableQuery } from "#lib/table-state.js";
    import { LIST_DEFAULTS, fetchRunnerList } from "#lib/list-pages.js";
    import { PagedList } from "#lib/paged-list.svelte.js";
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

    // Seeded from the URL by the load, so a shared/reloaded link restores
    // the exact view.
    let query = $derived<TableQuery>(data.query);
    const list = new PagedList(
        (after) =>
            user?.activeOrgId ? fetchRunnerList(user.activeOrgId, query, after) : undefined,
        () => query,
        (p) => p.runners,
        "Failed to load runners.",
    );
    let runners = $derived(list.page?.runners ?? []);
    const pages = list.pages;
    const loadData = () => list.load();

    // Adopt the load's first page before it renders.
    $effect.pre(() => {
        const { list: page, loadError, cursors } = data;
        untrack(() => list.adopt(page, loadError, cursors));
    });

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
    $effect(() => list.refetch(!!user?.activeOrgId, 150));
    // Runners come and go on their own; keep Online/Offline current.
    $effect(() => {
        if (!user?.activeOrgId) return;
        return liveRefresh(() => list.load(true));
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
    {#if list.error}
        <div class="p-8">
            <ErrorState
                title="Couldn't load runners"
                message={list.error}
                onRetry={() => loadData()}
            />
        </div>
    {:else}
        <RunnersListPage
            {runners}
            {pages}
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
