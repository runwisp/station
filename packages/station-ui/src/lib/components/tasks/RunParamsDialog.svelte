<!--
  Run now for a task with parameters: one field per parameter, seeded with
  the value it runs with by default. Only the changed values are passed.
-->
<script lang="ts">
    import { untrack } from "svelte";
    import { Button, Checkbox, Input, Modal, Select } from "@runwisp/ui";
    import { changedValues, paramDefaults, paramError, taskParams } from "./params.js";
    import type { Task } from "./types.js";

    let {
        open = $bindable(false),
        task,
        offline = false,
        onRun,
    }: {
        open?: boolean;
        task: Task;
        /** The task's runner is offline: the run waits for it. */
        offline?: boolean;
        onRun: (inputValues: Record<string, string>) => void;
    } = $props();

    const params = $derived(taskParams(task));
    // What each parameter runs with when it isn't passed.
    const defaults = $derived(paramDefaults(task));
    let values = $state<Record<string, string>>({});
    // Each opening starts from the defaults again.
    $effect.pre(() => {
        if (open) values = untrack(() => ({ ...defaults }));
    });
    const invalid = $derived(params.some(([name, p]) => paramError(p, values[name] ?? "")));
    const idBase = $props.id();

    function submit(e: SubmitEvent) {
        e.preventDefault();
        if (invalid) return;
        open = false;
        onRun(changedValues(values, defaults));
    }
</script>

{#snippet footer()}
    <div class="flex w-full justify-end gap-3">
        <Button variant="ghost" onclick={() => (open = false)}>Cancel</Button>
        <Button variant="primary" type="submit" form="{idBase}-form" disabled={invalid}>Run</Button>
    </div>
{/snippet}

<Modal
    bind:open
    title="Run with parameters"
    description={offline
        ? `${task.runnerId} is offline: the run waits until it reconnects.`
        : undefined}
    {footer}
>
    <form id="{idBase}-form" class="space-y-4" onsubmit={submit}>
        {#each params as [name, p] (name)}
            {@const id = `${idBase}-${name}`}
            {#if p.kind === "flag"}
                <Checkbox
                    label={name}
                    description={p.description}
                    checked={values[name] === "true"}
                    onchange={(e) => (values[name] = String(e.currentTarget.checked))}
                />
            {:else if p.choices?.length && !p.allowCustom}
                <Select
                    {id}
                    label={p.required ? `${name} *` : name}
                    hint={paramError(p, values[name] ?? "") || p.description}
                    bind:value={values[name]}
                    options={p.choices.map((c) => ({ value: c, label: c }))}
                />
            {:else}
                <Input
                    {id}
                    label={p.required ? `${name} *` : name}
                    hint={paramError(p, values[name] ?? "") || p.description}
                    bind:value={values[name]}
                    inputmode={p.type === "number" ? "decimal" : undefined}
                    list={p.choices?.length ? `${id}-choices` : undefined}
                />
                {#if p.choices?.length}
                    <datalist id="{id}-choices">
                        {#each p.choices as c (c)}<option value={c}></option>{/each}
                    </datalist>
                {/if}
            {/if}
        {/each}
    </form>
</Modal>
