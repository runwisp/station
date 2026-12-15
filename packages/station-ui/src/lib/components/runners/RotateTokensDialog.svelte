<script lang="ts">
    import { AlertDialog, Button, Checkbox, Modal } from "@runwisp/ui";
    import TokenField from "./TokenField.svelte";
    import { toastFailure } from "../../utils/toast-failure.js";

    // Rotating the tokens of several runners, then showing each new token
    // once. Open it with prompt(ids). New tokens alone undo nothing, so only
    // revoking the old ones is put as a danger confirm.
    let {
        onRotate,
    }: {
        /** Mints a token per runner (revokeOld: revoke its others after). */
        onRotate: (
            ids: string[],
            revokeOld: boolean,
        ) => Promise<{ runnerId: string; token: string }[]>;
    } = $props();

    let confirmOpen = $state(false);
    let ids = $state<string[]>([]);
    let revokeOld = $state(false);
    let rotated = $state<{ runnerId: string; token: string }[]>([]);
    let rotatedOpen = $state(false);

    export function prompt(runnerIds: string[]) {
        ids = runnerIds;
        revokeOld = false;
        confirmOpen = true;
    }

    // The dialog stays open, busy, until the tokens are minted; a throw keeps it open.
    async function confirm() {
        try {
            rotated = await onRotate(ids, revokeOld);
        } catch (err) {
            toastFailure(err, "Couldn't rotate the tokens");
            throw err;
        }
        rotatedOpen = rotated.length > 0;
    }
</script>

<AlertDialog
    bind:open={confirmOpen}
    title={ids.length === 1
        ? `Rotate the token of ${ids[0]}?`
        : `Rotate the tokens of ${ids.length} runners?`}
    confirmLabel={revokeOld ? "Rotate and revoke" : "Rotate"}
    confirmVariant={revokeOld ? "danger" : "primary"}
    onConfirm={confirm}
>
    <Checkbox
        bind:checked={revokeOld}
        label="Also revoke their current tokens"
        description="Daemons still using one are disconnected."
    />
</AlertDialog>

<Modal bind:open={rotatedOpen} title="New runner tokens" size="lg">
    <div class="space-y-4">
        <p class="text-on-surface-muted text-sm">Copy them now: they aren't shown again.</p>
        {#each rotated as r (r.runnerId)}
            <div class="space-y-1">
                <div class="text-on-surface text-sm font-medium">{r.runnerId}</div>
                <TokenField token={r.token} />
            </div>
        {/each}
    </div>
    {#snippet footer()}
        <Button variant="primary" onclick={() => (rotatedOpen = false)}>Done</Button>
    {/snippet}
</Modal>
