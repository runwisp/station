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

