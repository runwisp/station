<script lang="ts">
    import { untrack } from "svelte";
    import { CursorPager, CursorPages, savedPageSize } from "@runwisp/station-ui";
    import { AlertDialog, Button, EmptyState, ErrorState, Spinner, Toggle } from "@runwisp/ui";
    import { toast } from "@runwisp/ui/utils/toast.svelte.js";
    import { MailCheck, Pencil, Plus, Trash } from "@lucide/svelte";
    import { errorMessage, toastError } from "#lib/api/errors.js";
    import RouteForm from "#lib/notifications/RouteForm.svelte";
    import {
        deleteRoute,
        isFailureKinds,
        kindPhrase,
        listNotifiers,
        listRoutes,
        routeInput,
        SEVERITIES,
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
            toastError(err, "Couldn't reload rules.");
        }
    }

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
            toast.success("Rule deleted.");
        } catch (err) {
            toastError(err, "Couldn't delete the rule.");
        }
    }

    function notifierName(id: string): string {
        return notifiers.find((n) => n.id === id)?.displayName ?? "(deleted channel)";
    }

    // "a run fails", "a run times out" → "a run fails or times out": one
    // phrase per subject (its first two words), in the rule's order.
    function kindGroups(kinds: string[]): string[] {
        const bySubject: Record<string, string[]> = {};
        for (const k of kinds) {
            const words = kindPhrase(k).split(" ");
            (bySubject[words.slice(0, 2).join(" ")] ??= []).push(words.slice(2).join(" "));
        }
        return Object.entries(bySubject).map(([subject, verbs]) => `${subject} ${orList(verbs)}`);
    }
    const orList = (xs: string[]) =>
        xs.length < 2 ? (xs[0] ?? "") : `${xs.slice(0, -1).join(", ")} or ${xs.at(-1)}`;

    // Runner events have no task, so a rule only about runners leaves the
    // task scope out of its sentence.
    function mentionsTasks(r: RouteDTO): boolean {
        const kinds = r.kinds ?? [];
        return kinds.length === 0 || kinds.some((k) => !k.startsWith("runner."));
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

<!-- One sentence per rule: "When anything fails on prod-1 → In-app inbox, Slack". -->
{#snippet rule(r: RouteDTO)}
    {@const kinds = r.kinds ?? []}
    When
    {#if kinds.length === 0}
        <span class="font-medium text-on-surface">anything</span> happens
    {:else if isFailureKinds(kinds)}
        <span class="font-medium text-on-surface">anything fails</span>
    {:else}
        {@const groups = kindGroups(kinds)}
        {#each groups as g, i (g)}{i === 0 ? "" : i === groups.length - 1 ? " or " : ", "}<span
                class="font-medium text-on-surface">{g}</span
            >{/each}
    {/if}
    {#if r.minSeverity}
        with severity
        <span class="font-medium text-on-surface"
            >{(
                SEVERITIES.find((s) => s.value === r.minSeverity)?.label ?? r.minSeverity
            ).toLowerCase()}</span
        >
    {/if}
    {@const globs = (r.taskGlob ?? "")
        .split(",")
        .map((g) => g.trim())
        .filter((g) => g && g !== "*")}
    {#if globs.length > 0 && mentionsTasks(r)}
        in tasks matching
        {#each globs as g, i (g)}{i === 0 ? "" : i === globs.length - 1 ? " or " : ", "}<code
                class="font-medium text-on-surface">{g}</code
            >{/each}
    {/if}
    {#if r.runnerIds?.length}
        on <span class="font-medium text-on-surface">{orList(r.runnerIds)}</span>
    {/if}
    →
    <span class="font-medium text-on-surface"
        >{(r.notifierIds ?? []).map(notifierName).join(", ") || "no channels"}</span
    >
{/snippet}

<div class="mb-4 flex items-center justify-between">
    <span class="text-sm text-on-surface-muted">Which events reach which channels.</span>
    {#if canManage}
        <Button variant="primary" size="sm" onclick={addRoute}>
            {#snippet icon()}<Plus size={16} />{/snippet}
            Add rule
        </Button>
    {/if}
</div>

{#if loadError}
    <ErrorState title="Couldn't load rules" message={loadError} onRetry={load} />
{:else if routesLoading && routes.length === 0}
    <div class="flex justify-center py-12"><Spinner /></div>
{:else if routes.length === 0}
    <EmptyState
        icon={MailCheck}
        title="No rules"
        description="Add a rule to send failures, or any other events, to a channel."
    />
{:else}
    <ul class="space-y-3">
        {#each routes as r (r.id)}
            <li class="rounded-[3px] bg-surface-raised px-4 py-3 shadow-card">
                <div class="flex items-center gap-3">
                    <p
                        class="min-w-0 flex-1 text-sm text-on-surface-muted"
                        class:opacity-50={!r.enabled}
                    >
                        {@render rule(r)}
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
                            <button
                                type="button"
                                class="flex h-8 w-8 items-center justify-center rounded-[3px] text-on-surface-faint hover:text-on-surface hover:bevel-neutral"
                                aria-label="Edit rule"
                                onclick={() => editRoute(r)}
                            >
                                <Pencil size={15} />
                            </button>
                            <button
                                type="button"
                                class="flex h-8 w-8 items-center justify-center rounded-[3px] text-on-surface-faint hover:text-danger-soft-text hover:bevel-danger-soft-text"
                                aria-label="Delete rule"
                                onclick={() => removeRoute(r)}
                            >
                                <Trash size={15} />
                            </button>
                        </div>
                    {/if}
                </div>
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
    title="Delete this rule?"
    description="Events it matched stop being delivered to its channels."
    confirmLabel="Delete"
    onConfirm={confirmRemoveRoute}
/>
