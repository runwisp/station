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

    // Action codes in words; an action added later shows its code until it is listed.
    const ACTION_TEXT: Record<string, string> = {
        "task.create": "Created a task",
        "task.update": "Changed a task",
        "task.delete": "Deleted a task",
        "task.delete_out_of_sync": "Removed out-of-sync tasks",
        "task.clear_overrides": "Reset a task to its synced config",
        "service.start": "Started a service",
        "service.stop": "Stopped a service",
        "service.restart": "Restarted a service",
        "run.start": "Started a run",
        "run.stop": "Stopped a run",
        "run.bulk_stop": "Stopped runs",
        "run.bulk_rerun": "Reran runs",
        "run.bulk_delete": "Moved runs to the trash",
        "run.bulk_restore": "Restored runs from the trash",
        "runner.create": "Added a runner",
        "runner.update": "Changed a runner",
        "runner.delete": "Deleted a runner",
        "runner.restart": "Restarted a runner's daemons",
        "runner.upgrade": "Upgraded a runner's daemons",
        "runner.token_create": "Created a runner token",
        "runner.token_revoke": "Revoked a runner token",
        "member.invite": "Invited a member",
        "member.invite_link": "Copied an invite link",
        "member.join": "Joined",
        "member.update": "Changed a member's access",
        "member.remove": "Removed a member",
        "member.leave": "Left the organization",
        "member.decline": "Declined an invite",
        "role.create": "Created a role",
        "role.update": "Changed a role",
        "role.delete": "Deleted a role",
        "api_token.create": "Created an API token",
        "api_token.revoke": "Revoked an API token",
        "notifier.create": "Added a notification channel",
        "notifier.update": "Changed a notification channel",
        "notifier.delete": "Deleted a notification channel",
        "notifier.test": "Sent a test notification",
        "notification_route.create": "Added a routing rule",
        "notification_route.update": "Changed a routing rule",
        "notification_route.delete": "Deleted a routing rule",
        "org.update": "Changed the organization",
        "settings.update": "Changed settings",
    };

    function targetLabel(e: AuditEvent): string {
        if (e.targetName) return e.targetName;
        if (e.targetKind === "run") return `Run #${e.targetId?.slice(-8).toUpperCase()}`;
        // Routing rules have no name.
        if (e.targetKind === "notification_route") return "Routing rule";
        return [e.targetKind?.replace("_", " "), e.targetId].filter(Boolean).join(" ");
    }

    function detailText(e: AuditEvent): string {
        return Object.entries(e.details ?? {})
            .filter(([k]) => k !== "taskId" && k !== "apiTokenId")
            .map(([k, v]) => {
                // Permission ids read as their labels ("tasks.read" → "View tasks").
                const name = (x: unknown) =>
                    /perm/i.test(k) ? permissionLabel(String(x)) : String(x);
                return `${k}: ${Array.isArray(v) ? v.map(name).join(", ") || "none" : name(v)}`;
            })
            .join(" · ");
    }

    const columns: Column<AuditEvent>[] = [
        { key: "at", label: "When", width: "190px", render: whenCell },
        { key: "actorName", label: "Who", width: "220px", render: whoCell },
        { key: "actorIp", label: "IP", width: "140px", render: ipCell },
        { key: "action", label: "What", render: whatCell },
        { key: "targetName", label: "Target", render: targetCell },
    ];
</script>

{#snippet whenCell(e: AuditEvent)}
    <span class="text-sm whitespace-nowrap text-on-surface-muted" title={e.at}>
        {formatDateTime(e.at)}
    </span>
{/snippet}

{#snippet whoCell(e: AuditEvent)}
    <span class="text-sm text-on-surface">{actor(e)}</span>
{/snippet}

{#snippet ipCell(e: AuditEvent)}
    <span class="font-mono text-xs text-on-surface-muted">{e.actorIp ?? ""}</span>
{/snippet}

{#snippet whatCell(e: AuditEvent)}
    <div class="min-w-0">
        <span class="text-sm text-on-surface" title={e.action}
            >{ACTION_TEXT[e.action] ?? e.action}</span
        >
        {#if detailText(e)}
            <span class="mt-0.5 block truncate text-xs text-on-surface-muted">{detailText(e)}</span>
        {/if}
    </div>
{/snippet}

{#snippet targetCell(e: AuditEvent)}
    {@const href = targetHref(e)}
    {#if href}
        <Link {href}>{targetLabel(e)}</Link>
    {:else}
        <span class="text-sm text-on-surface-muted">{targetLabel(e)}</span>
    {/if}
{/snippet}

{#snippet loadMoreFooter()}
    <div class="flex justify-center">
        <Button variant="secondary" size="sm" disabled={loadingMore} onclick={loadMore}>
            {loadingMore ? "Loading…" : "Load more"}
        </Button>
    </div>
{/snippet}

<RequireOrg {user}>
    <PageContainer>
        <PageHeader
            class="mb-6"
            title="Audit log"
            subtitle="Who changed what in this organization, newest first."
        />
        {#if unlicensed}
            <EmptyState
                icon={Lock}
                title="The audit log needs a license"
                description="Community installations don't record changes. With a license in force, every change to tasks, runners, members, roles, tokens and settings is recorded here."
            >
                {#snippet actions()}
                    {#if user?.instance.operator}
                        <LinkButton variant="secondary" href="/station">Add a license</LinkButton>
                    {/if}
                {/snippet}
            </EmptyState>
        {:else}
            <div class="mb-4 flex items-end justify-between gap-4">
                <div class="w-full max-w-xs">
                    <Select label="Action" bind:value={action} options={actionOptions} />
                </div>
                <LinkButton variant="secondary" href={exportHref} download>Export CSV</LinkButton>
            </div>
            {#if loadError}
                <ErrorState
                    title="Couldn't load the audit log"
                    message={loadError}
                    onRetry={reload}
                />
            {:else}
                <DataGrid
                    {columns}
                    data={events}
                    rowKey="id"
                    {loading}
                    emptyMessage="Nothing recorded yet."
                    footer={nextCursor ? loadMoreFooter : undefined}
                />
            {/if}
        {/if}
    </PageContainer>
</RequireOrg>
