<script lang="ts">
    import { apiClient } from "#lib/api/client.js";
    import type { components } from "#lib/api/schema.js";
    import { errorMessage, toastError, unwrap } from "#lib/api/errors.js";
    import { can, gotoForbidden, permissionLabel } from "#lib/auth/permissions.js";
    import RequireOrg from "#lib/components/RequireOrg.svelte";
    import { Lock } from "@lucide/svelte";
    import {
        Button,
        DataGrid,
        EmptyState,
        ErrorState,
        Link,
        LinkButton,
        PageContainer,
        PageHeader,
        Select,
        type Column,
    } from "@runwisp/ui";
    import { formatDateTime } from "@runwisp/ui/utils/format.js";
    import { publishTrail } from "@runwisp/station-ui";
    import { untrack } from "svelte";
    import type { PageData } from "./$types";

    type AuditEvent = components["schemas"]["AuditEventDTO"];

    let { data }: { data: PageData } = $props();
    publishTrail(() => [{ label: "Settings", href: "/settings" }, { label: "Audit log" }]);
    let user = $derived(data.user);
    let orgId = $derived(user?.activeOrgId ?? "");
    let unlicensed = $derived(data.unlicensed);

    let events = $state<AuditEvent[]>([]);
    let nextCursor = $state("");
    let loading = $state(false);
    let loadingMore = $state(false);
    let loadError = $state<string | null>(null);
    let action = $state("");

    // Prefix filters over the action names (<target kind>.<verb>).
    const actionOptions = [
        { value: "", label: "All actions" },
        { value: "task.", label: "Tasks and schedules" },
        { value: "service.", label: "Services" },
        { value: "run.", label: "Runs and stops" },
        { value: "runner.", label: "Runners" },
        { value: "member.", label: "Members" },
        { value: "role.", label: "Roles" },
        { value: "api_token.", label: "API tokens" },
        { value: "notif", label: "Notifications" },
        { value: "org.", label: "Organization" },
        { value: "settings.", label: "Settings" },
    ];

    // Bumped by every reload, so a page for a filter no longer on screen
    // (a Load more racing a filter change) is dropped.
    let loadSeq = 0;
    class Stale extends Error {}
    async function load(after = "") {
        const seq = loadSeq;
        const res = unwrap(
            await apiClient.GET("/api/v1/orgs/{orgId}/audit-events", {
                params: {
                    path: { orgId },
                    query: { limit: 50, after: after || undefined, action: action || undefined },
                },
            }),
        );
        if (seq !== loadSeq) throw new Stale();
        nextCursor = res.nextCursor ?? "";
        return res.events ?? [];
    }

    // The same filter as the table, every page of it.
    const exportHref = $derived(
        `/api/v1/orgs/${encodeURIComponent(orgId)}/audit-events/export` +
            (action ? `?action=${encodeURIComponent(action)}` : ""),
    );

    function reload() {
        const seq = ++loadSeq;
        loading = true;
        loadError = null;
        load()
            .then((page) => (events = page))
            .catch((err) => {
                if (!(err instanceof Stale))
                    loadError = errorMessage(err, "The audit log couldn't be loaded.");
            })
            .finally(() => {
                if (seq === loadSeq) loading = false;
            });
    }

    // The filter of the events on screen, so the effect below skips the
    // page the load already brought.
    let shownAction: string | null = null;
    $effect.pre(() => {
        const { events: first, nextCursor: next, loadError: error } = data;
        untrack(() => {
            events = first ?? [];
            nextCursor = next;
            loadError = error;
            shownAction = first || error ? "" : null;
        });
    });

    $effect(() => {
        if (!orgId) return;
        if (!can(user?.permissions ?? [], "org.manage.audit")) {
            gotoForbidden("org.manage.audit");
            return;
        }
        // Reload when the filter changes.
        if (unlicensed || action === shownAction) return;
        shownAction = action;
        reload();
    });

    async function loadMore() {
        loadingMore = true;
        try {
            events = [...events, ...(await load(nextCursor))];
        } catch (err) {
            if (!(err instanceof Stale)) toastError(err, "Couldn't load more events.");
        } finally {
            loadingMore = false;
        }
    }

    function actor(e: AuditEvent): string {
        if (e.actorKind === "system") return "System";
        const name = e.actorName || "deleted user";
        return e.actorKind === "api_token" ? `${name} (API token)` : name;
    }

    // Where the target lives now; nothing for a target the event removed.
    function targetHref(e: AuditEvent): string | undefined {
        if (/\.(delete|remove|revoke|leave)/.test(e.action) || !e.targetId) return undefined;
        const taskId = e.details?.taskId;
        switch (e.targetKind) {
            case "task":
                return `/tasks/${e.targetId}`;
            case "run":
                return typeof taskId === "string"
                    ? `/tasks/${taskId}/runs/${e.targetId}`
                    : undefined;
            case "runner":
                return `/runners/${e.targetId}`;
            case "member":
                return `/members/${e.targetId}`;
            case "role":
                return `/roles/${e.targetId}`;
            case "api_token":
                return "/api-tokens";
            case "notifier":
                return "/settings/notifications?tab=channels";
            case "notification_route":
                return "/settings/notifications?tab=routing";
            case "org":
                return "/settings";
        }
        return undefined;
    }

