<script lang="ts">
    import SectionHeading from "../SectionHeading.svelte";
    import { Card, Button } from "@runwisp/ui";
    import EnvEditor from "../tasks/EnvEditor.svelte";
    import {
        envProblem,
        fromEnvRows,
        savedSecretNames,
        toEnvRows,
        type EnvRow,
    } from "../tasks/env-rows.js";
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
        } catch {
            // onSave toasted it; the rows stay as they were.
        } finally {
            saving = false;
        }
    }
</script>

<section class="space-y-4">
    <SectionHeading>Runner variables</SectionHeading>
    <Card padding="none">
        <div class="space-y-4 p-6">
            <EnvEditor
                bind:value={rows}
                readonly={!onSave || saving}
                {blockedReason}
                emptyText="No runner variables set."
            />
            {#if onSave}
                <div class="flex justify-end">
                    <Button
                        variant="secondary"
                        onclick={save}
                        loading={saving}
                        disabled={!dirty || !!envProblem(rows)}
                    >
                        Save variables
                    </Button>
                </div>
            {/if}
        </div>
    </Card>
</section>
