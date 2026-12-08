<script lang="ts">
    import { Card, Button } from "@runwisp/ui";
    import { Terminal } from "@lucide/svelte";
    import KeyValueCollection, {
        type KeyValue,
    } from "../tasks/script-editor/KeyValueCollection.svelte";
    import { fromEnvRows, toEnvRows } from "../tasks/env-rows.js";

    // The runner's variables: merged under the env of every task whose env
    // Station supplies. Saved on its own, apart from the runner's other settings.
    let {
        env,
        onSave,
    }: {
        env: Record<string, string> | null | undefined;
        /** Omit for a read-only viewer. */
        onSave?: (env: Record<string, string>) => Promise<void>;
    } = $props();

    let rows = $state<KeyValue[]>([]);
    let saved = $state("{}");
    // Re-seed when the saved env changes (a load, or this save landing).
    $effect(() => {
        const incoming = JSON.stringify(env ?? {});
        if (incoming !== saved) {
            saved = incoming;
            rows = toEnvRows(env);
        }
    });
    const dirty = $derived(JSON.stringify(fromEnvRows(rows)) !== saved);
    let saving = $state(false);

    async function save() {
        if (!onSave) return;
        saving = true;
        try {
            await onSave(fromEnvRows(rows));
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
            <KeyValueCollection
                label="Environment variables"
                bind:value={rows}
                keyPlaceholder="NAME"
                valuePlaceholder="value"
                readonly={!onSave}
                hint="Every Station task on this runner gets these. A task's own variables win."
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
