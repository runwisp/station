<script lang="ts">
    import { untrack } from "svelte";
    import { CursorPager, CursorPages, savedPageSize } from "@runwisp/station-ui";
    import {
        AlertDialog,
        Button,
        Card,
        Dropdown,
        EmptyState,
        ErrorState,
        Spinner,
        Toggle,
    } from "@runwisp/ui";
    import { Pencil, Plus, Trash } from "@lucide/svelte";
    import { errorMessage, toastError } from "#lib/api/errors.js";
    import RouteForm from "#lib/notifications/RouteForm.svelte";
    import RuleSentence from "#lib/notifications/RuleSentence.svelte";
    import {
        deleteRoute,
        listNotifiers,
        listRoutes,
        routeInput,
        updateRoute,
        type NotifierDTO,
        type RouteDTO,
    } from "#lib/api/notifications.js";

    interface Props {
        orgId: string;
        canManage: boolean;
        /** The first page and the channels, when the page's load brought them. */
        initial?: {
            routes: Awaited<ReturnType<typeof listRoutes>>;
            notifiers: Awaited<ReturnType<typeof listNotifiers>>;
        } | null;
    }

    let { orgId, canManage, initial }: Props = $props();

    let routes = $state<RouteDTO[]>([]);
    const pages = new CursorPages();
    let pageSize = $state(savedPageSize());
    // Only the newest load may write: a slow earlier page must not replace
    // the one on screen.
    let loadSeq = 0;
    let notifiers = $state<NotifierDTO[]>([]);
    let routesLoading = $state(false);
    let routeFormOpen = $state(false);
    let editingRoute = $state<RouteDTO | null>(null);
    // A failed load must not read as "No routing rules".
    let loadError = $state<string | null>(null);

    function routePage() {
        return listRoutes(orgId, { limit: pageSize, after: pages.after });
    }

    // Rules need the channel list too, to name their channels and to feed
    // the rule form. An org has at most 200 channels: one page holds them.
    async function load() {
        const seq = ++loadSeq;
        routesLoading = true;
        try {
            const [routesRes, notifiersRes] = await Promise.all([
                routePage(),
                listNotifiers(orgId, { limit: 200 }),
            ]);
            if (seq !== loadSeq) return;
            routes = routesRes.routes ?? [];
            pages.settle(routesRes, routes.length);
            notifiers = notifiersRes.notifiers ?? [];
            loadError = null;
        } catch (err) {
            if (seq === loadSeq) loadError = errorMessage(err, "Failed to load rules.");
        } finally {
            if (seq === loadSeq) routesLoading = false;
        }
    }

    async function loadRoutes() {
        const seq = ++loadSeq;
        try {
            const res = await routePage();
            if (seq !== loadSeq) return;
            routes = res.routes ?? [];
            pages.settle(res, routes.length);
        } catch (err) {
            if (seq === loadSeq) toastError(err, "Couldn't reload rules.");
        }
    }

    // The page's top bar carries the Add button once there is a row; while
    // empty, the empty state carries it instead.
    export const isEmpty = () => routes.length === 0;
    export const add = () => addRoute();

    function addRoute() {
        editingRoute = null;
        routeFormOpen = true;
    }

    function editRoute(r: RouteDTO) {
        editingRoute = r;
        routeFormOpen = true;
    }

    // A rule is paused and resumed from its row; the switch shows the change
    // at once and flips back if the save fails.
    async function setEnabled(r: RouteDTO, on: boolean) {
        r.enabled = on;
        try {
            await updateRoute(orgId, r.id, { ...routeInput(r), enabled: on });
        } catch (err) {
            r.enabled = !on;
            toastError(err, "Couldn't save the rule.");
        }
    }

    let deletingRoute = $state<RouteDTO | null>(null);
    let deleteOpen = $state(false);

    function removeRoute(r: RouteDTO) {
        deletingRoute = r;
        deleteOpen = true;
    }

    async function confirmRemoveRoute() {
        if (!deletingRoute) return;
        try {
            await deleteRoute(orgId, deletingRoute.id);
            await loadRoutes();
        } catch (err) {
            toastError(err, "Couldn't delete the rule.");
        }
    }

    // Another org or page size starts over from the first page.
    $effect(() => {
        void [orgId, pageSize];
        untrack(() => pages.reset());
    });
    // The first time, take the page's load instead when it brought the lists.
    let first = untrack(() => initial);
    $effect(() => {
        void [orgId, pages.after, pageSize];
        untrack(() => {
            if (!first) return void load();
            routes = first.routes.routes ?? [];
            pages.settle(first.routes, routes.length);
            notifiers = first.notifiers.notifiers ?? [];
            first = null;
        });
    });
</script>

{#snippet addButton()}
    <Button variant="primary" size="sm" onclick={addRoute}>
        {#snippet icon()}<Plus size={16} />{/snippet}
        New rule
    </Button>
{/snippet}

{#if loadError}
    <ErrorState title="Couldn't load rules" message={loadError} onRetry={load} />
{:else if routesLoading && routes.length === 0}
    <div class="flex justify-center py-12"><Spinner /></div>
{:else if routes.length === 0}
    <EmptyState title="No rules">
        {#snippet actions()}
            {#if canManage}{@render addButton()}{/if}
        {/snippet}
    </EmptyState>
{:else}
    <ul class="space-y-3">
        {#each routes as r (r.id)}
            <li>
                <Card padding="none" bodyClass="px-4 py-3">
                    <div class="flex items-center gap-3">
                        <p
                            class="min-w-0 flex-1 text-sm text-on-surface-muted"
                            class:opacity-50={!r.enabled}
                        >
                            <RuleSentence route={r} {notifiers} />
                        </p>
                        {#if canManage}
                            <div class="flex shrink-0 items-center gap-1">
                                <Toggle
                                    size="sm"
                                    checked={r.enabled}
                                    label="Enabled"
                                    class="mr-1 [&>div]:sr-only"
                                    onchange={(on) => setEnabled(r, on)}
                                />
                                <Dropdown
                                    triggerLabel="Actions for this rule"
                                    items={[
                                        {
                                            label: "Edit",
                                            icon: Pencil,
                                            onClick: () => editRoute(r),
                                        },
                                        { divider: true },
                                        {
                                            label: "Delete",
                                            icon: Trash,
                                            danger: true,
                                            onClick: () => removeRoute(r),
                                        },
                                    ]}
                                />
                            </div>
                        {/if}
                    </div>
                </Card>
            </li>
        {/each}
    </ul>
    <div class="mt-4">
        <CursorPager {pages} count={routes.length} bind:pageSize />
    </div>
{/if}

<RouteForm
    bind:open={routeFormOpen}
    {orgId}
    route={editingRoute}
    {notifiers}
    onSaved={loadRoutes}
/>

<AlertDialog
    bind:open={deleteOpen}
    title="Delete rule?"
    confirmLabel="Delete rule"
    onConfirm={confirmRemoveRoute}
>
    <div class="space-y-2 text-on-surface-muted">
        {#if deletingRoute}<p><RuleSentence route={deletingRoute} {notifiers} /></p>{/if}
        <p>Events it matched stop being delivered to its channels.</p>
    </div>
</AlertDialog>
