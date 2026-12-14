<script lang="ts">
    import { Card, Button } from "@runwisp/ui";
    import { Terminal } from "@lucide/svelte";
    import EnvEditor from "../tasks/EnvEditor.svelte";
    import { fromEnvRows, savedSecretNames, toEnvRows, type EnvRow } from "../tasks/env-rows.js";
    import type { SecretPatch, SecretRef } from "../tasks/types.js";

    // The runner's variables and secrets: merged under the env of every task
    // whose env Station supplies. Saved on their own, apart from the runner's
    // other settings.
    let {
        env,
        secrets,
        onSave,
        blockedReason,
    }: {
        env: Record<string, string> | null | undefined;
        /** The saved secrets' names. */
        secrets?: SecretRef[] | null;
        /** Omit for a read-only viewer. */
        onSave?: (env: Record<string, string>, secrets: SecretPatch) => Promise<void>;
        /** Why runs won't get the secrets (an old daemon); shown under the variables. */
        blockedReason?: string;
    } = $props();

    let rows = $state<EnvRow[]>([]);
    let saved = $state("");
    // Re-seed when the saved env or secrets change (a load, or this save landing).
    $effect(() => {
        const incoming = JSON.stringify([env ?? {}, secrets ?? []]);
        if (incoming !== saved) {
            saved = incoming;
            rows = toEnvRows(env, secrets);
        }
    });
    const next = $derived(fromEnvRows(rows, savedSecretNames(secrets)));
    const dirty = $derived(
        JSON.stringify(next.env) !== JSON.stringify(env ?? {}) ||
            Object.keys(next.secrets).length > 0,
    );
    let saving = $state(false);

    async function save() {
        if (!onSave) return;
        saving = true;
        try {
            await onSave(next.env, next.secrets);
            // The same saved values reload as they were: re-seed anyway, so the
            // saved secrets show sealed and the patch isn't sent twice.
            saved = "";
        } finally {
            saving = false;
        }
    }
</script>

<section class="space-y-4">
    <h3
        data-rw-heading
        class="text-on-surface-muted flex items-center gap-2 font-mono text-xs font-medium tracking-[0.14em] uppercase"
    >
        <Terminal size={16} /> Runner variables
    </h3>
    <Card padding="none">
        <div class="space-y-4 p-6">
            <EnvEditor
                label="Environment variables"
                bind:value={rows}
                readonly={!onSave}
                {blockedReason}
                emptyText="No runner variables set."
            />
            {#if onSave}
                <div class="flex justify-end">
                    <Button variant="primary" onclick={save} loading={saving} disabled={!dirty}>
                        Save variables
                    </Button>
                </div>
            {/if}
        </div>
    </Card>
</section>
