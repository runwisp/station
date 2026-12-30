<script lang="ts">
    import { onMount } from "svelte";
    import { errorMessage } from "#lib/api/errors.js";
    import { toastFailure } from "@runwisp/station-ui/utils/toast-failure.js";
    import { Alert, Button, Modal, Tabs } from "@runwisp/ui";
    import { formatDateTime } from "@runwisp/ui/utils/format.js";
    import { fetchTaskChange, restoreTaskChange } from "./api.js";
    import {
        changeText,
        diffGroups,
        restoreMirrors,
        restoreNotes,
        type DiffGroup,
        type TaskChange,
        type TaskChangeCopy,
    } from "./history.js";

    // One change of a task: what it did, and restoring the version before it.
    let {
        orgId,
        taskId,
        change,
        actor,
        several,
        onRestored,
        onClose,
    }: {
        orgId: string;
        taskId: string;
        change: TaskChange;
        /** Who made it, for a viewer who can read the audit log. */
        actor?: string;
        /** The task shows several runners, so the change names its own. */
        several: boolean;
        /** Takes the restored fields into the page; unset when the viewer can't restore. */
        onRestored?: (fields: string[]) => Promise<void>;
        onClose: () => void;
    } = $props();

    let copies = $state.raw<TaskChangeCopy[] | null>(null);
    let error = $state("");
    let restoring = $state(false);
    let tab = $state("change");

    onMount(async () => {
        try {
            copies = await fetchTaskChange(orgId, taskId, change.id, change.runnerIds);
        } catch (err) {
            error = errorMessage(err, "Couldn't load the change.");
        }
    });

    const restores = $derived(!!copies?.some((c) => c.restore.length > 0));
    // Its own view only when it does more or less than undo the change.
    const compare = $derived(!!copies && restores && !restoreMirrors(copies));
    const notes = $derived(copies && onRestored ? restoreNotes(copies) : []);

    async function restore() {
        if (!copies || !onRestored) return;
        restoring = true;
        try {
            await restoreTaskChange(orgId, taskId, change.id, change.runnerIds);
            await onRestored([...new Set(copies.flatMap((c) => c.restore.map((f) => f.field)))]);
            onClose();
        } catch (err) {
            toastFailure(err, "Couldn't restore the version.");
        } finally {
            restoring = false;
        }
    }
</script>

{#snippet diffs(groups: DiffGroup[])}
    <div class="space-y-5">
        {#each groups as group (group.runnerIds[0])}
            {#if groups.length > 1}
                <h3 class="text-sm font-semibold text-on-surface">{group.runnerIds.join(", ")}</h3>
            {/if}
            {#each group.fields as field (field.field)}
                <section>
                    <h4 class="mb-1.5 text-sm text-on-surface-muted">{field.label}</h4>
                    <div
                        class="rounded-[3px] bg-surface-sunken py-1.5 font-mono text-[13px] leading-5"
                    >
                        {#each field.lines as line, i (i)}
                            {#if line.op === "gap"}
                                <div class="px-3 py-1 text-xs text-on-surface-faint">
                                    {line.text}
                                </div>
                            {:else}
                                <div
                                    class="flex gap-2 px-3 {line.op === '-'
                                        ? 'bg-danger-soft text-danger-soft-text'
                                        : line.op === '+'
                                          ? 'bg-success-soft text-success-soft-text'
                                          : 'text-on-surface-muted'}"
                                >
                                    <span class="w-2 shrink-0 whitespace-pre select-none"
                                        >{line.op}</span
                                    >
                                    <span class="min-w-0 break-all whitespace-pre-wrap"
                                        >{line.text}</span
                                    >
                                </div>
                            {/if}
                        {/each}
                    </div>
                </section>
            {/each}
        {/each}
    </div>
{/snippet}

{#snippet changed()}
    {@render diffs(diffGroups(copies!, "changed"))}
    {#if change.secretsSet.length + change.secretsRemoved.length > 0}
        <section class="mt-5 first:mt-0">
            <h4 class="mb-1.5 text-sm text-on-surface-muted">Secrets</h4>
            <ul class="text-sm text-on-surface">
                {#each change.secretsSet as name (name)}
                    <li><span class="font-mono text-[13px]">{name}</span> set</li>
                {/each}
                {#each change.secretsRemoved as name (name)}
                    <li><span class="font-mono text-[13px]">{name}</span> removed</li>
                {/each}
            </ul>
        </section>
    {/if}
{/snippet}

{#snippet footer()}
    {#if notes.length > 0}
        <Alert variant="warning" class="mb-4">
            {#each notes as note (note)}
                <p>{note}</p>
            {/each}
        </Alert>
    {/if}
    <div class="flex flex-wrap items-center justify-end gap-3">
        {#if !restores}
            <span class="text-sm text-on-surface-muted">Already as it was before this change</span>
        {/if}
        <Button onclick={restore} loading={restoring} disabled={!restores}>
            Restore version before this change
        </Button>
    </div>
{/snippet}

<Modal
    open
    size="full"
    title={changeText(change)}
    description={[
        ...(actor ? [actor] : []),
        formatDateTime(change.at),
        ...(several ? [`on ${change.runnerIds.join(", ")}`] : []),
    ].join(" · ")}
    {onClose}
    footer={copies && onRestored ? footer : undefined}
>
    {#if error}
        <p class="text-sm text-on-surface-muted">{error}</p>
    {:else if !copies}
        <p class="text-sm text-on-surface-muted">Loading…</p>
    {:else if compare}
        <Tabs
            bind:activeTab={tab}
            tabs={[
                { id: "change", label: "This change" },
                { id: "restore", label: "If restored now" },
            ]}
        >
            {#snippet children(id)}
                {#if id === "restore"}
                    {@render diffs(diffGroups(copies!, "restore"))}
                {:else}
                    {@render changed()}
                {/if}
            {/snippet}
        </Tabs>
    {:else}
        {@render changed()}
    {/if}
</Modal>
