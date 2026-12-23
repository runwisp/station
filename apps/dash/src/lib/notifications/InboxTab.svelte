<script lang="ts">
    import { goto } from "$app/navigation";
    import { Button, DataGrid, EmptyState, ErrorState, LinkButton, type Column } from "@runwisp/ui";
    import {
        formatCalendarDate,
        formatDateTime,
        formatDayMonth,
        formatTimeHM,
    } from "@runwisp/ui/utils/format.js";
    import { Mail, MailOpen, Settings } from "@lucide/svelte";
    import { errorMessage, toastError } from "#lib/api/errors.js";
    import { inbox, notificationHref, SEVERITY_LABEL } from "#lib/notifications/inbox.svelte.js";
    import {
        listInbox,
        markAllNotificationsRead,
        type InboxFilter,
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
        /** One task's or runner's notifications only, as its page lists them;
         * the unread count and Mark all read are then left out. */
        filter?: InboxFilter;
        /** Name each item's runner (one task's copies on several runners). */
        showRunner?: boolean;
    }

    let { orgId, canManage, initial, filter, showRunner = false }: Props = $props();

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
            const page = await listInbox(orgId, undefined, filter);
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
            const page = await listInbox(orgId, nextCursor, filter);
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

    // Short as a mail client: today's clock time, else the day; exact on hover.
    function formatTime(iso: string): string {
        const d = new Date(iso);
        if (!Number.isFinite(d.getTime())) return "";
        const now = new Date();
        if (d.toDateString() === now.toDateString()) return formatTimeHM(d);
        return d.getFullYear() === now.getFullYear() ? formatDayMonth(d) : formatCalendarDate(d);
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
    <!-- A minmax(0,1fr) grid has no minimum width, so on a phone the table
         stays on screen; a long title wraps there and truncates wider up. -->
    <div class="grid grid-cols-[minmax(0,1fr)]">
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
                <!-- Two lines: the event and its time, then the detail. -->
                <div class="flex items-baseline gap-3">
                    <!-- A real link, so the row opens from the keyboard and in a new tab.
                     The row click still opens it with the mouse; the link stops
                     that click so it doesn't navigate twice, and marks it read. -->
                    {#if href}
                        <a
                            {href}
                            class="relative min-w-0 flex-1 text-sm text-on-surface hover:underline max-sm:break-words sm:truncate"
                            class:font-semibold={!n.readAt}
                            title={n.title}
                            onclick={(e: MouseEvent) => {
                                e.stopPropagation();
                                markOpened(n);
                            }}>{@render titleText(n)}</a
                        >
                    {:else}
                        <span
                            class="relative min-w-0 flex-1 text-sm text-on-surface max-sm:break-words sm:truncate"
                            class:font-semibold={!n.readAt}
                            title={n.title}>{@render titleText(n)}</span
                        >
                    {/if}
                    <span
                        class="shrink-0 text-xs text-on-surface-faint tabular-nums"
                        title={formatDateTime(new Date(n.lastOccurredAt))}
                        >{formatTime(n.lastOccurredAt)}</span
                    >
                </div>
                {#if n.body || n.count > 1 || (showRunner && n.runnerId)}
                    <!-- The body is the detail and the exit code; the title already
                     names the event. -->
                    <span
                        class="mt-0.5 flex min-w-0 items-center gap-2 text-xs text-on-surface-muted"
                    >
                        {#if showRunner && n.runnerId}<span class="shrink-0">{n.runnerId}</span
                            >{/if}
                        {#if n.body}<span class="truncate" title={n.body}>{n.body}</span>{/if}
                        {#if n.count > 1}
                            <span
                                class="shrink-0 rounded-[3px] bg-surface-sunken px-1"
                                title="Happened {n.count} times">×{n.count}</span
                            >
                        {/if}
                    </span>
                {/if}
            </div>
        </div>
    </div>
{/snippet}

{#snippet inboxEmpty()}
    <EmptyState
        title="No notifications yet"
        description={filter
            ? "Events the rules send to the inbox show up here."
            : "Failed runs and offline runners show up here."}
    >
        {#snippet actions()}
            {#if canManage && !filter}
                <LinkButton variant="secondary" href="/settings/notifications"
                    >Review rules</LinkButton
                >
            {/if}
        {/snippet}
    </EmptyState>
{/snippet}

{#snippet loadMoreFooter()}
    <div class="flex justify-center">
        <Button variant="secondary" size="sm" loading={loadingMore} onclick={loadMore}>
            Load more
        </Button>
    </div>
{/snippet}

{#if !filter}<div class="mb-4 flex items-center justify-between gap-2">
        <span class="text-sm whitespace-nowrap text-on-surface-muted">
            {inbox.unreadCount > 0 ? `${inbox.unreadCount} unread` : "All caught up"}
        </span>
        <div class="flex items-center gap-2">
            {#if inbox.unreadCount > 0}
                <Button variant="secondary" size="sm" class="whitespace-nowrap" onclick={markAll}
                    >Mark all read</Button
                >
            {/if}
            <!-- Also the way in for custom roles without org.read, whose sidebar
             has no Settings; the settings page shows them read-only. -->
            <LinkButton variant="secondary" size="sm" href="/settings/notifications">
                {#snippet icon()}<Settings size={14} />{/snippet}
                <span class="max-sm:sr-only">Notification settings</span></LinkButton
            >
        </div>
    </div>{/if}

{#if loadError}
    <ErrorState title="Couldn't load notifications" message={loadError} onRetry={loadInbox} />
{:else}
    <!-- The text takes the whole row, so the time ends beside the row's button. -->
    <DataGrid
        class="[&_td:first-child]:w-full"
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
            {@const label = n.readAt ? "Mark unread" : "Mark read"}
            <button
                type="button"
                class="inline-flex shrink-0 rounded-[3px] p-1.5 align-middle text-on-surface-muted hover:text-on-surface hover:bevel-neutral"
                aria-label={label}
                title={label}
                onclick={(e) => {
                    e.stopPropagation();
                    void toggleRead(n);
                }}
            >
                {#if n.readAt}<Mail size={16} />{:else}<MailOpen size={16} />{/if}
            </button>
        {/snippet}
    </DataGrid>
{/if}
