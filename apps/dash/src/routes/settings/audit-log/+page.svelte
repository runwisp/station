<script lang="ts">
    import { apiClient } from "#lib/api/client.js";
    import { errorMessage, toastError, unwrap } from "#lib/api/errors.js";
    import { can, gotoForbidden, permissionLabel } from "#lib/auth/permissions.js";
    import {
        actionText,
        auditActor,
        auditQuery,
        auditTargetLabel,
        type AuditEvent,
    } from "#lib/audit.js";
    import RequireOrg from "#lib/components/RequireOrg.svelte";
    import {
        Button,
        Card,
        DataGrid,
        EmptyState,
        ErrorState,
        Link,
        LinkButton,
        PageContainer,
        Select,
        type Column,
    } from "@runwisp/ui";
    import { formatDateTime } from "@runwisp/ui/utils/format.js";
    import { PageTitle } from "@runwisp/station-ui";
    import { untrack } from "svelte";
    import type { PageData } from "./$types";

    let { data }: { data: PageData } = $props();
    let user = $derived(data.user);
    let orgId = $derived(user?.activeOrgId ?? "");
    let unlicensed = $derived(data.unlicensed);
    // One target's or one user's events, from the URL (a "View all" link).
    let targetId = $derived(data.filter.targetId);
    let actorId = $derived(data.filter.actor);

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
        { value: "check_in.", label: "Check-ins" },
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
                    query: {
                        limit: 50,
                        after: after || undefined,
                        action: action || undefined,
                        targetId,
                        actor: actorId,
                    },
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
            auditQuery({ action, targetId, actor: actorId }),
    );

    // Whose or what's events the URL narrowed the log to; the events name it.
    const filterLabel = $derived(
        actorId
            ? `Changes by ${events[0]?.actorName || "one member"}`
            : targetId
              ? `Changes to ${events[0] ? auditTargetLabel(events[0]) : "one item"}`
              : "",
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
            // The load brought the unfiltered page for the URL's target.
            action = "";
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
                return "/settings/api-tokens";
            case "notifier":
                return "/settings/notifications?tab=channels";
            case "notification_route":
                return "/settings/notifications";
            case "org":
                return "/settings";
        }
        return undefined;
    }

    // The change in its task's history, which shows what it did line by line.
    function changeHref(e: AuditEvent): string | undefined {
        const id = e.details?.changeId;
        return typeof id === "string" ? `/tasks/${e.targetId}?tab=changes&change=${id}` : undefined;
    }

    function detailText(e: AuditEvent): string {
        return Object.entries(e.details ?? {})
            .filter(([k]) => k !== "taskId" && k !== "apiTokenId" && k !== "changeId")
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
    <span class="text-sm text-on-surface">{auditActor(e)}</span>
{/snippet}

{#snippet ipCell(e: AuditEvent)}
    <span class="font-mono text-xs text-on-surface-muted">{e.actorIp ?? ""}</span>
{/snippet}

{#snippet whatCell(e: AuditEvent)}
    {@const href = changeHref(e)}
    <div class="min-w-0">
        {#if href}
            <Link {href}>{actionText(e)}</Link>
        {:else}
            <span class="text-sm text-on-surface" title={e.action}>{actionText(e)}</span>
        {/if}
        {#if detailText(e)}
            <span class="mt-0.5 block truncate text-xs text-on-surface-muted">{detailText(e)}</span>
        {/if}
    </div>
{/snippet}

{#snippet targetCell(e: AuditEvent)}
    {@const href = targetHref(e)}
    {#if href}
        <Link {href}>{auditTargetLabel(e)}</Link>
    {:else}
        <span class="text-sm text-on-surface-muted">{auditTargetLabel(e)}</span>
    {/if}
{/snippet}

{#snippet loadMoreFooter()}
    <div class="flex justify-center">
        <Button variant="secondary" size="sm" loading={loadingMore} onclick={loadMore}>
            Load more
        </Button>
    </div>
{/snippet}

<RequireOrg {user}>
    <PageContainer>
        <PageTitle title="Audit log" parents={[{ label: "Settings", href: "/settings" }]} />
        {#if unlicensed}
            <Card padding="none"
                ><EmptyState title="The audit log needs a license">
                    {#snippet actions()}
                        {#if user?.instance.operator}
                            <LinkButton variant="secondary" href="/station"
                                >Add a license</LinkButton
                            >
                        {/if}
                    {/snippet}
                </EmptyState></Card
            >
        {:else}
            <div class="mb-4 flex items-end justify-between gap-4">
                <div class="w-full max-w-xs">
                    <Select label="Action" bind:value={action} options={actionOptions} />
                </div>
                <LinkButton variant="secondary" href={exportHref} download>Export CSV</LinkButton>
            </div>
            {#if filterLabel}
                <p class="mb-4 text-sm text-on-surface-muted">
                    {filterLabel} · <Link href="/settings/audit-log">Show all</Link>
                </p>
            {/if}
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
