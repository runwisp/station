<script lang="ts">
    import { untrack } from "svelte";
    import { ArrowRight, Link2, Plus, X } from "@lucide/svelte";
    import { AccordionItem, Button, Select } from "@runwisp/ui";
    import { toast } from "@runwisp/ui/utils/toast.svelte.js";
    import { extractErrorMessage } from "@runwisp/ui/utils/error.js";
    import { alreadyReported } from "@runwisp/station-common";
    import type { TaskTrigger, TaskTriggerCondition } from "./types.js";

    // Trigger chains: when this task finishes, run another one. Changes save
    // immediately (onChange replaces the whole set), outside the task form.
    let {
        triggers,
        targets,
        onSearch,
        onChange,
    }: {
        triggers: TaskTrigger[];
        /** Tasks matching the picker's search (the task itself excluded). */
        targets: { id: string; name: string }[];
        /** Searches the org's tasks; the host answers through targets. */
        onSearch?: (query: string) => void;
        onChange: (triggers: TaskTrigger[]) => Promise<void>;
    } = $props();

    const conditionLabels: Record<TaskTriggerCondition, string> = {
        success: "succeeds",
        failure: "fails",
        always: "finishes",
    };
    const conditionOptions = (Object.keys(conditionLabels) as TaskTriggerCondition[]).map((c) => ({
        value: c,
        label: `When it ${conditionLabels[c]}`,
    }));

    // Expanded on load when something is configured; the user owns it after.
    let open = $state(untrack(() => triggers.length > 0));
    let newTarget = $state<string>("");
    let newCondition = $state<TaskTriggerCondition>("success");
    let busy = $state(false);

    const targetName = (id: string) =>
        triggers.find((t) => t.targetTaskId === id)?.targetName ??
        targets.find((t) => t.id === id)?.name ??
        id;

    async function save(next: TaskTrigger[]) {
        busy = true;
        try {
            await onChange(next);
            return true;
        } catch (err) {
            if (!alreadyReported(err))
                toast.error(extractErrorMessage(err, "Failed to save triggers"));
            return false;
        } finally {
            busy = false;
        }
    }

    async function add() {
        if (!newTarget) return;
        const dup = triggers.some(
            (t) => t.targetTaskId === newTarget && t.condition === newCondition,
        );
        if (dup) return;
        const added: TaskTrigger = {
            targetTaskId: newTarget,
            condition: newCondition,
            targetName: targets.find((t) => t.id === newTarget)?.name,
        };
        if (await save([...triggers, added])) {
            newTarget = "";
        }
    }
</script>

<div class="mt-6 max-w-4xl">
    <AccordionItem variant="framed" bind:open>
        {#snippet title()}
            <span class="flex items-center gap-2.5">
                <Link2 size={16} class="text-on-surface-faint" />
                <span class="text-on-surface text-sm font-medium">Triggers</span>
                <span class="text-on-surface-faint text-xs">
                    {triggers.length
                        ? `Runs ${triggers.length} task${triggers.length === 1 ? "" : "s"} after this one`
                        : "Run other tasks after this one"}
                </span>
            </span>
        {/snippet}
        <div class="space-y-4">
            {#if triggers.length}
                <ul class="divide-outline-faint border-outline-faint divide-y rounded-[3px] border">
                    {#each triggers as t (t.targetTaskId + t.condition)}
                        <li class="flex items-center gap-3 px-4 py-2.5 text-sm">
                            <span class="text-on-surface-muted"
                                >When this task {conditionLabels[t.condition]}</span
                            >
                            <ArrowRight size={14} class="text-on-surface-faint" />
                            <span
                                class="text-on-surface flex-1 truncate font-medium"
                                title={targetName(t.targetTaskId)}
                                >{targetName(t.targetTaskId)}</span
                            >
                            <button
                                type="button"
                                class="text-on-surface-faint hover:text-danger rounded-[3px] p-1"
                                aria-label="Remove trigger for {targetName(t.targetTaskId)}"
                                disabled={busy}
                                onclick={() => save(triggers.filter((x) => x !== t))}
                            >
                                <X size={14} />
                            </button>
                        </li>
                    {/each}
                </ul>
            {/if}
            <div class="grid grid-cols-1 items-end gap-3 sm:grid-cols-[1fr_1fr_auto]">
                <Select
                    label="Condition"
                    bind:value={newCondition}
                    options={conditionOptions}
                    disabled={busy}
                />
                <Select
                    label="Run task"
                    bind:value={newTarget}
                    options={targets.map((t) => ({ value: t.id, label: t.name }))}
                    searchable={!!onSearch || targets.length > 5}
                    onsearch={onSearch}
                    placeholder="Select a task…"
                    disabled={busy}
                />
                <Button variant="secondary" disabled={busy || !newTarget} onclick={add}>
                    {#snippet icon()}<Plus size={14} />{/snippet}
                    Add
                </Button>
            </div>
        </div>
    </AccordionItem>
</div>
