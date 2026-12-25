<!-- One parameter's settings: a new one, or name's to change. The form gets the
     whole parameter at once, so it never holds a half-typed one. -->
<script lang="ts">
    import { untrack } from "svelte";
    import { Button, Checkbox, Input, Modal, Select, Textarea } from "@runwisp/ui";
    import {
        PARAM_KINDS,
        paramChoicesError,
        paramDefaultError,
        paramKind,
        paramNameError,
    } from "./param-edit.js";
    import type { TaskParam } from "./types.js";

    let {
        open = $bindable(false),
        name: savedName,
        param,
        taken,
        envOnly,
        onDone,
    }: {
        open?: boolean;
        /** The parameter to change; undefined adds one. */
        name?: string;
        /** Its settings; the default is the value it runs with. */
        param?: TaskParam;
        /** The other parameters' names. */
        taken: string[];
        /** The script takes nothing but environment variables. */
        envOnly: boolean;
        onDone: (name: string, param: TaskParam) => void;
    } = $props();

    let form = $state({
        name: "",
        kind: "env",
        type: "string",
        default: "",
        choices: "",
        required: false,
        allowCustom: false,
        description: "",
    });
    // The name's error waits for a try: an empty new form isn't wrong yet.
    let tried = $state(false);
    const formId = $props.id();

    // Each opening starts from the parameter again.
    $effect.pre(() => {
        if (!open) return;
        untrack(() => {
            tried = false;
            form = {
                name: savedName ?? "",
                kind: param ? paramKind(param) : "env",
                type: param?.type || "string",
                default: param?.default ?? "",
                choices: (param?.choices ?? []).join("\n"),
                required: param?.required ?? false,
                allowCustom: param?.allowCustom ?? false,
                description: param?.description ?? "",
            };
        });
    });

    const flag = $derived(form.kind === "flag");
    const choices = $derived(
        flag ? [] : [...new Set(form.choices.split("\n").map((c) => c.trim()))].filter(Boolean),
    );
    const name = $derived(form.name.trim());
    const defaultValue = $derived.by(() => {
        // A flag is on or off; what was typed for another kind is neither.
        if (flag) return ["true", "false"].includes(form.default) ? form.default : undefined;
        // Blank is no default, unless the parameter came with an empty one.
        return form.default || (param?.default === "" ? "" : undefined);
    });
    const next: TaskParam = $derived({
        kind: form.kind,
        type: form.type,
        required: form.required,
        default: defaultValue,
        choices,
        allowCustom: form.allowCustom,
        description: form.description.trim(),
    });
    const kinds = $derived(
        PARAM_KINDS.filter(
            (k) => !envOnly || k.value === "env" || (param && k.value === paramKind(param)),
        ),
    );
    const nameError = $derived(paramNameError(name, next, taken));
    const defaultError = $derived(flag ? "" : paramDefaultError(next));
    const choicesError = $derived(flag ? "" : paramChoicesError(next));

    function submit(e: SubmitEvent) {
        e.preventDefault();
        tried = true;
        if (nameError || defaultError || choicesError) return;
        open = false;
        onDone(name, next);
    }
</script>

{#snippet footer()}
    <div class="flex w-full justify-end gap-3">
        <Button variant="ghost" onclick={() => (open = false)}>Cancel</Button>
        <Button variant="primary" type="submit" form="{formId}-form">
            {savedName === undefined ? "Add parameter" : "Change parameter"}
        </Button>
    </div>
{/snippet}

<Modal
    bind:open
    size="lg"
    title={savedName === undefined ? "Add parameter" : `Change ${savedName}`}
    {footer}
>
    <form id="{formId}-form" class="space-y-4" onsubmit={submit} novalidate>
        <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
            <!-- Input clears an error it owns on the next keystroke, valid or
                 not; these stay for as long as they hold. -->
            <Input
                label="Name"
                bind:value={form.name}
                autocomplete="off"
                autocapitalize="off"
                spellcheck="false"
                bind:error={
                    () => (tried || (name && taken.includes(name)) ? nameError : undefined),
                    () => {}
                }
            />
            {#if kinds.length > 1}
                <Select label="Pass as" bind:value={form.kind} options={[...kinds]} />
            {/if}
            {#if !flag}
                <Select
                    label="Type"
                    bind:value={form.type}
                    options={[
                        { value: "string", label: "Text" },
                        { value: "number", label: "Number" },
                    ]}
                />
                {#if choices.length > 0 && !form.allowCustom}
                    <Select
                        label="Default"
                        bind:value={form.default}
                        error={defaultError}
                        options={[
                            { value: "", label: "None" },
                            ...choices.map((c) => ({ value: c, label: c })),
                        ]}
                    />
                {:else}
                    <Input
                        label="Default"
                        bind:value={form.default}
                        bind:error={() => defaultError, () => {}}
                    />
                {/if}
            {/if}
        </div>
        {#if flag}
            <Checkbox
                label="On by default"
                checked={form.default === "true"}
                onchange={(e) => (form.default = e.currentTarget.checked ? "true" : "")}
            />
        {:else}
            <Checkbox label="Required" bind:checked={form.required} />
            <Textarea
                label="Choices, one per line"
                rows={3}
                bind:value={form.choices}
                error={choicesError}
            />
            {#if choices.length > 0}
                <Checkbox label="Allow other values" bind:checked={form.allowCustom} />
            {/if}
        {/if}
        <Input label="Description" bind:value={form.description} />
    </form>
</Modal>
