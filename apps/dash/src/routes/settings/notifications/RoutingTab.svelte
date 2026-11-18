<script lang="ts">
    import { untrack } from "svelte";
    import { CursorPager, CursorPages, savedPageSize } from "@runwisp/station-ui";
    import { AlertDialog, Badge, Button, EmptyState, ErrorState, Spinner } from "@runwisp/ui";
    import { toast } from "@runwisp/ui/utils/toast.svelte.js";
    import { MailCheck, Pencil, Plus, Trash } from "@lucide/svelte";
    import { errorMessage, toastError } from "#lib/api/errors.js";
    import RouteForm from "#lib/notifications/RouteForm.svelte";
    import {
        deleteRoute,
        kindPhrase,
        listNotifiers,
        listRoutes,
        SEVERITIES,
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

    // Runner events have no task, so a rule only about runners leaves the
    // task scope out of its sentence.
    function mentionsTasks(r: RouteDTO): boolean {
        const kinds = r.kinds ?? [];
        return kinds.length === 0 || kinds.some((k) => !k.startsWith("runner."));
    }

