<script lang="ts">
    import { goto } from "$app/navigation";
    import { Button, DataGrid, EmptyState, ErrorState, LinkButton, type Column } from "@runwisp/ui";
    import { formatDateTime } from "@runwisp/ui/utils/format.js";
    import { Bell } from "@lucide/svelte";
    import { errorMessage, toastError } from "#lib/api/errors.js";
    import { inbox, notificationHref, SEVERITY_LABEL } from "#lib/notifications/inbox.svelte.js";
    import {
        listInbox,
        markAllNotificationsRead,
        markNotificationRead,
        markNotificationUnread,
        type InboxPage,
        type NotificationDTO,
    } from "#lib/api/notifications.js";
    import { untrack } from "svelte";

    interface Props {
        orgId: string;
        /** Offers the routing rules when the inbox is empty. */
        canManage: boolean;
        /** The first page, when the page's load brought it. */
        initial?: InboxPage | null;
    }

    let { orgId, canManage, initial }: Props = $props();

    let notifications = $state<NotificationDTO[]>([]);
    let nextCursor = $state("");
    let inboxLoading = $state(false);
    let loadingMore = $state(false);
    // A failed load must not read as "No notifications yet".
    let loadError = $state<string | null>(null);

    async function loadInbox() {
        inboxLoading = true;
        loadError = null;
        try {
            const page = await listInbox(orgId);
            notifications = page.notifications;
            nextCursor = page.nextCursor;
            inbox.unreadCount = page.unreadCount;
        } catch (err) {
            loadError = errorMessage(err, "Failed to load notifications.");
        } finally {
            inboxLoading = false;
        }
    }

    async function loadMore() {
        if (!nextCursor) return;
        loadingMore = true;
        try {
            const page = await listInbox(orgId, nextCursor);
            notifications = [...notifications, ...page.notifications];
            nextCursor = page.nextCursor;
        } catch (err) {
            toastError(err, "Couldn't load more notifications.");
        } finally {
            loadingMore = false;
        }
    }

    async function toggleRead(n: NotificationDTO) {
        const wasRead = !!n.readAt;
        try {
            if (wasRead) {
                await markNotificationUnread(orgId, n.id);
            } else {
                await markNotificationRead(orgId, n.id);
            }
            n.readAt = wasRead ? undefined : new Date().toISOString();
            notifications = [...notifications];
            await inbox.refresh();
        } catch (err) {
            toastError(err, "Couldn't update the notification.");
        }
    }

    async function markAll() {
        try {
            await markAllNotificationsRead(orgId);
            const now = new Date().toISOString();
            notifications = notifications.map((n) => (n.readAt ? n : { ...n, readAt: now }));
            await inbox.refresh();
        } catch (err) {
            toastError(err, "Couldn't mark all read.");
        }
    }

    // Opening an item reads it, as clicking it in the bell does.
    function markOpened(n: NotificationDTO) {
        if (!n.readAt) void toggleRead(n);
    }
    function open(n: NotificationDTO) {
        markOpened(n);
        const href = notificationHref(n);
        if (href) goto(href);
    }

    function formatTime(iso: string): string {
        const d = new Date(iso);
        return Number.isFinite(d.getTime()) ? formatDateTime(d) : "";
    }

    // Single headerless column: the whole row is one composite feed cell.
    const columns: Column<NotificationDTO>[] = [
        { key: "title", label: "", render: notificationCell },
    ];

    // Reload when the active org changes; the first time, take the page's
    // load instead when it brought the list.
    let first = untrack(() => initial);
    $effect(() => {
        void orgId;
        if (first) {
            notifications = first.notifications;
            nextCursor = first.nextCursor;
            inbox.unreadCount = first.unreadCount;
            first = null;
            return;
        }
        void loadInbox();
    });
</script>

{#snippet titleText(n: NotificationDTO)}
    <span class="sr-only">{SEVERITY_LABEL[n.severity] ?? n.severity}:</span>
    {n.title}{#if !n.readAt}<span class="sr-only"> (unread)</span>{/if}
{/snippet}

{#snippet notificationCell(n: NotificationDTO)}
    {@const href = notificationHref(n)}
    <div class="flex items-start gap-3">
        <span
            class="mt-1.5 h-2 w-2 shrink-0 rounded-full"
            class:bg-danger={n.severity === "error"}
            class:bg-warning={n.severity === "warn"}
            class:bg-outline-hover={n.severity !== "error" && n.severity !== "warn"}
            class:opacity-30={!!n.readAt}
            aria-hidden="true"
        ></span>
        <div class="min-w-0 flex-1">
            <!-- A real link, so the row opens from the keyboard and in a new tab.
                 The row click still opens it with the mouse; the link stops
                 that click so it doesn't navigate twice, and marks it read. -->
            {#if href}
                <a
                    {href}
                    class="block truncate text-sm text-on-surface hover:underline"
                    class:font-semibold={!n.readAt}
                    title={n.title}
                    onclick={(e: MouseEvent) => {
                        e.stopPropagation();
                        markOpened(n);
                    }}>{@render titleText(n)}</a
                >
            {:else}
                <span
                    class="block truncate text-sm text-on-surface"
                    class:font-semibold={!n.readAt}
                    title={n.title}>{@render titleText(n)}</span
                >
            {/if}
            {#if n.body}
                <!-- The body is the detail and the exit code; the title already
                     names the event. -->
                <span class="mt-0.5 block truncate text-xs text-on-surface-muted" title={n.body}
                    >{n.body}</span
                >
            {/if}
            <span class="mt-1 flex flex-wrap items-center gap-2 text-xs text-on-surface-faint">
                <span>{formatTime(n.lastOccurredAt)}</span>
                {#if n.count > 1}
                    <span class="rounded-[3px] bg-surface-sunken px-1 text-on-surface-muted"
                        >×{n.count}</span
                    >
                {/if}
            </span>
        </div>
    </div>
{/snippet}

{#snippet inboxEmpty()}
    <EmptyState
        icon={Bell}
        title="No notifications yet"
        description="Failed runs, offline runners and other events land here, as routing rules send them to the in-app inbox."
    >
        {#snippet actions()}
            {#if canManage}
                <LinkButton variant="secondary" href="/settings/notifications?tab=routing"
                    >Review routing</LinkButton
                >
            {/if}
        {/snippet}
    </EmptyState>
{/snippet}

{#snippet loadMoreFooter()}
    <div class="flex justify-center">
        <Button variant="secondary" size="sm" disabled={loadingMore} onclick={loadMore}>
            {loadingMore ? "Loading…" : "Load more"}
        </Button>
    </div>
{/snippet}

<div class="mb-4 flex items-center justify-between">
    <span class="text-sm text-on-surface-muted">
        {inbox.unreadCount > 0 ? `${inbox.unreadCount} unread` : "All caught up"}
    </span>
    {#if inbox.unreadCount > 0}
        <Button variant="secondary" size="sm" onclick={markAll}>Mark all read</Button>
    {/if}
</div>

{#if loadError}
    <ErrorState title="Couldn't load notifications" message={loadError} onRetry={loadInbox} />
{:else}
    <DataGrid
        {columns}
        data={notifications}
        rowKey="id"
        showHeader={false}
        loading={inboxLoading}
        emptyState={inboxEmpty}
        onRowClick={open}
        footer={nextCursor ? loadMoreFooter : undefined}
    >
        {#snippet rowAction(n)}
            <button
                type="button"
                class="shrink-0 text-xs text-on-surface-muted hover:text-on-surface"
                onclick={(e) => {
                    e.stopPropagation();
                    void toggleRead(n);
                }}
            >
                {n.readAt ? "Mark unread" : "Mark read"}
            </button>
        {/snippet}
    </DataGrid>
{/if}
