<script lang="ts">
    import { untrack } from "svelte";
    import { CursorPager, CursorPages, savedPageSize } from "@runwisp/station-ui";
    import {
        Badge,
        Button,
        DataGrid,
        Dropdown,
        EmptyState,
        ErrorState,
        TickingNow,
        type Column,
        AlertDialog,
        formatRelativeTime,
    } from "@runwisp/ui";
    import { toast } from "@runwisp/ui/utils/toast.svelte.js";
    import { Pencil, Plus, Power, Radio, Send, Trash } from "@lucide/svelte";
    import { errorMessage, toastError } from "#lib/api/errors.js";
    import NotifierForm from "#lib/notifications/NotifierForm.svelte";
    import {
        channelLabel,
        deleteNotifier,
        listNotifiers,
        testNotifier,
        updateNotifier,
        type NotifierDTO,
        type NotifierType,
    } from "#lib/api/notifications.js";

    interface Props {
        orgId: string;
        canManage: boolean;
        sendmailEnabled: boolean;
        /** The first page, when the page's load brought it. */
        initial?: Awaited<ReturnType<typeof listNotifiers>> | null;
    }

    let { orgId, canManage, sendmailEnabled, initial }: Props = $props();

    let notifiers = $state<NotifierDTO[]>([]);
    const pages = new CursorPages();
    let pageSize = $state(savedPageSize());
    // Only the newest load may write: a slow earlier page must not replace
    // the one on screen.
    let loadSeq = 0;
    let channelsLoading = $state(false);
    let notifierFormOpen = $state(false);
    let editingNotifier = $state<NotifierDTO | null>(null);
    let confirmOpen = $state(false);
    let toDelete = $state<NotifierDTO | null>(null);
    // A failed load must not read as "No channels yet".
    let loadError = $state<string | null>(null);

    const clock = new TickingNow(1000);
    $effect(() => clock.start());

    async function loadNotifiers() {
        const seq = ++loadSeq;
        channelsLoading = true;
        try {
            const res = await listNotifiers(orgId, { limit: pageSize, after: pages.after });
            if (seq !== loadSeq) return;
            notifiers = res.notifiers ?? [];
            pages.settle(res, notifiers.length);
            loadError = null;
        } catch (err) {
            if (seq === loadSeq) loadError = errorMessage(err, "Failed to load channels.");
        } finally {
            if (seq === loadSeq) channelsLoading = false;
        }
    }

    function addNotifier() {
        editingNotifier = null;
        notifierFormOpen = true;
    }

    function editNotifier(n: NotifierDTO) {
        editingNotifier = n;
        notifierFormOpen = true;
    }

    async function toggleNotifierEnabled(n: NotifierDTO) {
        try {
            // Secrets blank → preserved; config round-trips unchanged.
            await updateNotifier(orgId, n.id, {
                type: n.type as NotifierType,
                displayName: n.displayName,
                enabled: !n.enabled,
                config: n.config ?? {},
                secrets: {},
            });
            await loadNotifiers();
        } catch (err) {
            toastError(err, `Couldn't update ${n.displayName}.`);
        }
    }

    async function sendTest(n: NotifierDTO) {
        try {
            await testNotifier(orgId, n.id);
            toast.success(`Test sent to ${n.displayName}.`);
        } catch (err) {
            toastError(err, `Test delivery to ${n.displayName} failed.`);
        }
    }

    function promptDelete(n: NotifierDTO) {
        toDelete = n;
        confirmOpen = true;
    }

    async function handleConfirmDelete() {
        const n = toDelete;
        if (!n) return;
        try {
            await deleteNotifier(orgId, n.id);
            await loadNotifiers();
            toast.success("Channel deleted.");
        } catch (err) {
            toastError(err, `Couldn't delete ${n.displayName}.`);
        }
    }

    const columns: Column<NotifierDTO>[] = [
        { key: "displayName", label: "Channel", render: channelCell },
        { key: "lastOkAt", label: "Last delivery", render: deliveryCell },
        { key: "enabled", label: "Status", width: "140px", render: statusCell },
    ];

    // The newer of the channel's last success and last failure.
    function lastDelivery(n: NotifierDTO): { ok: boolean; at: string } | null {
        const ok = n.lastOkAt ? Date.parse(n.lastOkAt) : 0;
        const failed = n.lastErrorAt ? Date.parse(n.lastErrorAt) : 0;
        if (!ok && !failed) return null;
        return failed > ok ? { ok: false, at: n.lastErrorAt! } : { ok: true, at: n.lastOkAt! };
    }

    // Another org or page size starts over from the first page.
    $effect(() => {
        void [orgId, pageSize];
        untrack(() => pages.reset());
    });
    // The first time, take the page's load instead when it brought the list.
    let first = untrack(() => initial);
    $effect(() => {
        void [orgId, pages.after, pageSize];
        untrack(() => {
            if (!first) return void loadNotifiers();
            notifiers = first.notifiers ?? [];
            pages.settle(first, notifiers.length);
            first = null;
        });
    });
</script>

{#snippet channelCell(n: NotifierDTO)}
    <div class="flex items-center gap-3">
        <div
            class="flex h-9 w-9 items-center justify-center rounded-[3px] border border-outline bg-surface text-on-surface-muted"
        >
            <Radio size={18} />
        </div>
        <div class="min-w-0">
            <div class="truncate font-medium text-on-surface">{n.displayName}</div>
            <div class="text-xs text-on-surface-muted">{channelLabel(n.type)}</div>
        </div>
    </div>
{/snippet}

{#snippet deliveryCell(n: NotifierDTO)}
    {@const last = lastDelivery(n)}
    {#if !last}
        <span class="text-xs text-on-surface-faint">—</span>
    {:else if last.ok}
        <span class="text-xs text-on-surface-muted"
            >Delivered {formatRelativeTime(last.at, clock.now)}</span
        >
    {:else}
        <div class="max-w-xs text-xs" title={n.lastError}>
            <div class="text-danger-soft-text">Failed {formatRelativeTime(last.at, clock.now)}</div>
            <div class="truncate text-on-surface-muted">{n.lastError}</div>
        </div>
    {/if}
{/snippet}

{#snippet statusCell(n: NotifierDTO)}
    <Badge variant={n.enabled ? "success" : "default"} size="sm">
        {n.enabled ? "Enabled" : "Disabled"}
    </Badge>
{/snippet}

{#snippet channelAction(n: NotifierDTO)}
    <Dropdown
        triggerLabel="Actions for {n.displayName}"
        items={[
            {
                label: n.enabled ? "Disable" : "Enable",
                icon: Power,
                onClick: () => toggleNotifierEnabled(n),
            },
            { label: "Edit configuration", icon: Pencil, onClick: () => editNotifier(n) },
            ...(n.type === "inapp"
                ? []
                : [{ label: "Send test", icon: Send, onClick: () => sendTest(n) }]),
            { divider: true },
            { label: "Delete", icon: Trash, danger: true, onClick: () => promptDelete(n) },
        ]}
    />
{/snippet}

{#snippet channelsEmpty()}
    <EmptyState
        icon={Radio}
        title="No channels yet"
        description="A channel is where notifications go: email, a webhook, Slack, Telegram and the like. Add one to start sending them."
    />
{/snippet}

<div class="mb-4 flex items-center justify-between">
    <span class="text-sm text-on-surface-muted">Where notifications are delivered.</span>
    {#if canManage}
        <Button variant="primary" size="sm" onclick={addNotifier}>
            {#snippet icon()}<Plus size={16} />{/snippet}
            Add channel
        </Button>
    {/if}
</div>

{#if loadError}
    <ErrorState title="Couldn't load channels" message={loadError} onRetry={loadNotifiers} />
{:else}
    <DataGrid
        {columns}
        data={notifiers}
        rowKey="id"
        loading={channelsLoading}
        emptyState={channelsEmpty}
    >
        {#snippet rowAction(n)}
            {#if canManage}
                {@render channelAction(n)}
            {/if}
        {/snippet}
        {#snippet footer()}
            <CursorPager {pages} count={notifiers.length} bind:pageSize />
        {/snippet}
    </DataGrid>
{/if}

<AlertDialog
    bind:open={confirmOpen}
    title="Delete channel?"
    confirmLabel="Delete"
    onConfirm={handleConfirmDelete}
>
    <div class="text-on-surface-muted">
        Delete channel <strong>{toDelete?.displayName}</strong>? Rules that send to it will stop
        using it.
    </div>
</AlertDialog>

<NotifierForm
    bind:open={notifierFormOpen}
    {orgId}
    notifier={editingNotifier}
    {sendmailEnabled}
    onSaved={loadNotifiers}
/>
