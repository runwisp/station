<script lang="ts">
    import { goto } from "$app/navigation";
    import { CheckCheck, Settings } from "@lucide/svelte";
    import { NotificationBell, TickingNow } from "@runwisp/ui";
    import { formatRelativeCompact } from "@runwisp/ui";
    import { inbox, notificationHref, SEVERITY_LABEL } from "#lib/notifications/inbox.svelte.js";
    import type { NotificationDTO } from "#lib/api/notifications.js";

    let open = $state(false);

    // Ticks the "Xm ago" labels, only while the dropdown is open.
    const clock = new TickingNow(1000);
    $effect(() => (open ? clock.start() : undefined));

    const SEVERITY_DOT: Record<string, string> = {
        error: "bg-danger",
        warn: "bg-warning",
        info: "bg-on-surface-faint",
    };

    function severityDot(sev: string): string {
        return SEVERITY_DOT[sev] ?? "bg-on-surface-faint";
    }

    async function handleItemClick(n: NotificationDTO) {
        open = false;
        await inbox.markRead(n.id);
        const href = notificationHref(n);
        if (href) goto(href);
    }
</script>

<!-- Unread badge is always danger-toned, whatever the severity. -->
<NotificationBell bind:open unread={inbox.unreadCount} tone="danger">
    {#snippet actions()}
        {#if inbox.unreadCount > 0}
            <button
                type="button"
                class="flex items-center gap-1 text-xs text-on-surface-muted hover:text-on-surface"
                onclick={() => inbox.markAllRead()}
            >
                <CheckCheck size={13} /> Mark all read
            </button>
        {/if}
        <a
            href="/settings/notifications"
            class="flex size-6 items-center justify-center rounded-[3px] text-on-surface-muted hover:text-on-surface hover:bevel-neutral"
            aria-label="Notification settings"
            title="Notification settings"
            onclick={() => (open = false)}
        >
            <Settings size={14} />
        </a>
    {/snippet}

    {#if inbox.recent.length === 0}
        <p class="py-6 text-center text-sm text-on-surface-muted">You're all caught up.</p>
    {:else}
        <ul class="-mx-1 max-h-96 overflow-auto">
            {#each inbox.recent as n (n.id)}
                <li>
                    <button
                        type="button"
                        class="flex w-full items-start gap-2.5 rounded-[3px] px-2 py-2 text-left hover:bevel-neutral"
                        onclick={() => handleItemClick(n)}
                    >
                        <span
                            class="mt-1.5 h-2 w-2 shrink-0 rounded-full {severityDot(n.severity)}"
                            class:opacity-30={!!n.readAt}
                            aria-hidden="true"
                        ></span>
                        <span class="min-w-0 flex-1">
                            <span
                                class="block truncate text-sm text-on-surface"
                                class:font-semibold={!n.readAt}
                            >
                                <span class="sr-only"
                                    >{SEVERITY_LABEL[n.severity] ?? n.severity}:</span
                                >
                                {n.title}
                            </span>
                            <span
                                class="mt-0.5 flex items-center gap-1.5 text-xs text-on-surface-muted"
                            >
                                <span class="truncate">{n.body}</span>
                                {#if n.count > 1}
                                    <span
                                        class="rounded-[3px] bg-surface-sunken px-1 text-[10px] text-on-surface-muted"
                                        >×{n.count}</span
                                    >
                                {/if}
                                <span class="ml-auto shrink-0"
                                    >{formatRelativeCompact(n.lastOccurredAt, clock.now)} ago</span
                                >
                            </span>
                        </span>
                    </button>
                </li>
            {/each}
        </ul>
    {/if}

    <div class="mt-2 border-t border-outline-faint pt-2">
        <a
            href="/notifications"
            class="block rounded-[3px] px-2 py-1.5 text-center text-sm text-on-surface-muted hover:text-on-surface hover:bevel-neutral"
            onclick={() => (open = false)}
        >
            View all notifications
        </a>
    </div>
</NotificationBell>
