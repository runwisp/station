<!--
  The task page's unsaved edits on a task on several runners: each field and
  the runners it goes to, with Review (every runner's saved and new value),
  Discard and Save. Save covers every runner with edits, picked or not, and
  says so when some aren't picked.
-->
<script lang="ts">
    import { AlertDialog, Button } from "@runwisp/ui";
    import { formatTomlValue, overrideLabel, runnerNames } from "./overrides.js";
    import type { FieldKey } from "./runner-edits.js";
    import type { RunnerScope } from "./types.js";

    let {
        scope,
        saving,
        onSave,
        onDiscard,
    }: {
        scope: RunnerScope;
        saving: boolean;
        onSave: () => void;
        onDiscard: () => void;
    } = $props();

    const drafts = $derived(scope.drafts);
    const total = $derived(scope.copies.length);
    const away = $derived(drafts.edited.filter((id) => !scope.selected.includes(id)));
    const text = (key: FieldKey, v: unknown) => formatTomlValue(key, v) ?? "not set";

    let reviewing = $state(false);
    let discardOpen = $state(false);
</script>

{#if drafts.edited.length > 0}
    <div
        class="frost frost-raised shadow-float sticky bottom-4 z-30 rounded-[3px] border px-4 py-3 text-sm"
        role="region"
        aria-label="Unsaved edits"
    >
        <div class="flex flex-wrap items-center gap-x-4 gap-y-2">
            <p class="min-w-0 flex-1">
                <span class="text-on-surface font-medium">Unsaved:</span>
                {#each drafts.pending as line, i (i)}
                    {i > 0 ? " · " : " "}{overrideLabel(line.key)} →
                    <span class="text-on-surface font-mono">{runnerNames(line.runners, total)}</span
                    >
                {/each}
            </p>
            <button
                type="button"
                class="text-primary text-xs font-medium hover:underline"
                aria-expanded={reviewing}
                onclick={() => (reviewing = !reviewing)}
            >
                {reviewing ? "Hide review" : "Review"}
            </button>
            <Button size="sm" variant="ghost" onclick={() => (discardOpen = true)}>Discard</Button>
            <Button size="sm" variant="primary" loading={saving} onclick={onSave}>
                Save to {runnerNames(drafts.edited, total)}
            </Button>
        </div>
        {#if away.length > 0}
            <p class="text-warning-soft-text mt-1.5 text-xs">
                {away.join(", ")}
                {away.length === 1
                    ? "isn't picked; its edits are"
                    : "aren't picked; their edits are"}
                saved too.
                <button
                    type="button"
                    class="text-primary font-medium hover:underline"
                    onclick={() => scope.select([...scope.selected, ...away])}>Pick them</button
                >
            </p>
        {/if}
        {#if reviewing}
            <table class="mt-3 w-full text-left text-xs">
                <thead class="text-on-surface-muted">
                    <tr
                        ><th class="py-1 pr-4 font-medium">Runner</th><th
                            class="py-1 pr-4 font-medium">Field</th
                        ><th class="py-1 font-medium">Saved → new</th></tr
                    >
                </thead>
                <tbody>
                    {#each drafts.edited as id (id)}
                        {#each Object.keys(drafts.edits[id] ?? {}) as k (k)}
                            {@const key = k as FieldKey}
                            <tr class="border-outline border-t">
                                <td class="py-1 pr-4 font-mono"
                                    >{id}{#if !scope.selected.includes(id)}<span
                                            class="text-on-surface-muted font-sans"
                                        >
                                            (not picked)</span
                                        >{/if}</td
                                >
                                <td class="py-1 pr-4">{overrideLabel(key)}</td>
                                <td
                                    class="max-w-0 truncate py-1 font-mono"
                                    title="{text(key, drafts.saved[id]?.[key])} → {text(
                                        key,
                                        drafts.value(id, key),
                                    )}"
                                >
                                    <span class="text-on-surface-muted"
                                        >{text(key, drafts.saved[id]?.[key])}</span
                                    >
                                    → {text(key, drafts.value(id, key))}
                                </td>
                            </tr>
                        {/each}
                    {/each}
                </tbody>
            </table>
        {/if}
    </div>
{/if}

<AlertDialog
    bind:open={discardOpen}
    title="Discard unsaved edits?"
    description="The unsaved edits on {runnerNames(drafts.edited, total)} are lost."
    confirmLabel="Discard"
    confirmVariant="danger"
    cancelLabel="Keep editing"
    onConfirm={onDiscard}
/>
