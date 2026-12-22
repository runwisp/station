<!-- The org's ping key, and rotating it. The old key keeps working for 7
     days, so jobs can be moved over without a missed ping. -->
<script lang="ts">
    import { AlertDialog, Button, CodeBlock, Modal } from "@runwisp/ui";
    import { formatCalendarDate } from "@runwisp/ui/utils/format.js";
    import { apiClient } from "#lib/api/client.js";
    import { toastError, unwrap } from "#lib/api/errors.js";
    import type { PingKey } from "./checkins.js";
    import { fetchPingKey } from "./api.js";

    let {
        open = $bindable(false),
        orgId,
        canRotate,
        onRotated,
    }: {
        open: boolean;
        orgId: string;
        canRotate: boolean;
        onRotated: () => void;
    } = $props();

    // The station's grace for a rotated-out key (oldKeyGrace in checkinmgmt).
    const OLD_KEY_DAYS = 7;

    let key = $state<PingKey | null>(null);
    let confirmOpen = $state(false);

    $effect(() => {
        if (!open) return;
        fetchPingKey(orgId).then(
            (k) => (key = k),
            (err) => {
                toastError(err, "Couldn't load the ping key.");
                open = false;
            },
        );
    });

    async function rotate() {
        try {
            key = unwrap(
                await apiClient.POST("/api/v1/orgs/{orgId}/ping-key/rotate", {
                    params: { path: { orgId } },
                }),
            );
            onRotated();
        } catch (err) {
            toastError(err, "Couldn't rotate the ping key.");
        }
    }

    const until = $derived(
        confirmOpen ? formatCalendarDate(new Date(Date.now() + OLD_KEY_DAYS * 86_400_000)) : "",
    );
</script>

<Modal bind:open title="Ping key" size="md">
    <div class="space-y-3">
        <CodeBlock
            code={key?.key ?? "…"}
            variant="surface"
            size="sm"
            copyable={!!key}
            class="[&_pre]:break-all [&_pre]:whitespace-pre-wrap"
        />
        {#if key?.oldKeyExpiresAt}
            <p class="text-sm text-warning-soft-text">
                The old key works until {formatCalendarDate(key.oldKeyExpiresAt)}.
            </p>
        {/if}
    </div>
    {#snippet footer()}
        <div class="flex justify-end gap-3">
            {#if canRotate}
                <Button variant="secondary" onclick={() => (confirmOpen = true)}>Rotate key</Button>
            {/if}
            <Button variant="primary" onclick={() => (open = false)}>Done</Button>
        </div>
    {/snippet}
</Modal>

<AlertDialog
    bind:open={confirmOpen}
    title="Rotate the ping key?"
    description="The old key keeps working until {until}. Machines still using it after that can't ping."
    confirmLabel="Rotate key"
    onConfirm={rotate}
/>
