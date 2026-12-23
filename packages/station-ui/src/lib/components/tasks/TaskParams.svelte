<!--
  The task's parameters: add, change, order (arguments are positional) and
  remove them. Read-only for a viewer, and while a runwisp.toml task runs its
  TOML's command: the parameters are that command's, so they change with a
  script override.
-->
<script lang="ts">
    import { ArrowDown, ArrowUp, Plus, Trash } from "@lucide/svelte";
    import { Button, Card } from "@runwisp/ui";
    import SectionHeading from "../SectionHeading.svelte";
    import Overridable from "./Overridable.svelte";
    import ParamDialog from "./ParamDialog.svelte";
    import { getTaskOverrides } from "./overrides.js";
    import { envOnly, paramKind, paramProblems, toDefinition, withoutValue } from "./param-edit.js";
    import { ownValues, paramDefaults, taskParams } from "./params.js";
    import type { TaskEditFields } from "./task-detail-state.js";
    import type { TaskParam, TaskSchedule } from "./types.js";

    let {
        form = $bindable(),
        schedules,
        readonly = false,
    }: { form: TaskEditFields; schedules: TaskSchedule[]; readonly?: boolean } = $props();

    const params = $derived(taskParams(form));
    const defaults = $derived(paramDefaults(form));
    const problems = $derived(paramProblems(form, schedules));
    const locked = $derived(readonly || !form.script);

    // Nothing to show or do: hidden, unless it is an override or differs
    // between the picked runners.
    const overrides = getTaskOverrides();
    const KEYS = ["inputDefinition", "defaultInput"] as const;
    const mixed = $derived.by(() => {
        const scope = overrides?.scope;
        return !!scope && scope.drafts.groups(KEYS, scope.selected).length > 1;
    });
    const shown = $derived(
        form.kind !== "service" &&
            (params.length > 0 ||
                !locked ||
                mixed ||
                !!overrides?.fields.includes("inputDefinition")),
    );

    let dialogOpen = $state(false);
    /** The parameter the dialog changes; undefined adds one. */
    let editing = $state<string>();
    const edited = $derived.by((): TaskParam | undefined => {
        const p = editing === undefined ? undefined : form.inputDefinition?.[editing];
        if (!p) return undefined;
        // The task's own value beats the declared default.
        const own = ownValues(form.defaultInput)[editing!];
        return typeof own === "string" ? { ...p, default: own } : p;
    });

    function openDialog(name?: string) {
        editing = name;
        dialogOpen = true;
    }

    function done(name: string, p: TaskParam) {
        const at = params.findIndex(([n]) => n === editing);
        const next: typeof params = [...params];
        next.splice(at < 0 ? next.length : at, at < 0 ? 0 : 1, [name, p]);
        form.inputDefinition = toDefinition(next);
        if (editing !== undefined) form.defaultInput = withoutValue(form.defaultInput, editing);
    }

    function remove(name: string) {
        form.inputDefinition = toDefinition(params.filter(([n]) => n !== name));
        form.defaultInput = withoutValue(form.defaultInput, name);
    }

    function move(from: number, to: number) {
        const next = [...params];
        next.splice(to, 0, ...next.splice(from, 1));
        form.inputDefinition = toDefinition(next);
    }

    const ICON =
        "text-on-surface-faint hover:bevel-neutral hover:text-on-surface focus-visible:ring-ring rounded-[3px] p-1.5 focus:outline-none focus-visible:ring-2";
</script>

{#snippet summary(name: string, p: TaskParam)}
    <span class="text-on-surface block font-mono break-all sm:w-48 sm:shrink-0">
        {name}{#if p.required}<span class="text-danger-soft-text"> *</span>{/if}
    </span>
    <span class="text-on-surface-muted block min-w-0 flex-1 space-y-0.5">
        <span class="block font-mono break-all">
            {p.kind === "flag" ? (defaults[name] === "true" ? "on" : "off") : defaults[name] || "–"}
            {#if p.choices?.length}
                <span class="text-on-surface-faint">
                    · {p.allowCustom ? "e.g." : "one of"}
                    {p.choices.join(", ")}
                </span>
            {:else if paramKind(p) === "arg"}
                <span class="text-on-surface-faint">· argument</span>
            {/if}
        </span>
        {#if p.description}<span class="block text-xs">{p.description}</span>{/if}
        {#if problems[name]}
            <span class="text-danger-soft-text block text-xs">{problems[name]}</span>
        {/if}
    </span>
{/snippet}

{#if shown}
    <section class="my-8 max-w-4xl space-y-4">
        <div class="flex items-center justify-between gap-4">
            <SectionHeading>Parameters</SectionHeading>
            <!-- The empty state has its own button. While the runners differ, one
                 set of parameters is picked first. -->
            {#if !locked && !mixed && params.length > 0}
                <Button variant="secondary" size="sm" onclick={() => openDialog()}>
                    {#snippet icon()}<Plus size={16} />{/snippet}
                    Add parameter
                </Button>
            {/if}
        </div>
        <Overridable label="Parameters" field={["inputDefinition", "inputValues", "defaultInput"]}>
            {#if params.length === 0}
                <div
                    class="border-outline-hover flex flex-wrap items-center justify-between gap-3 rounded-[3px] border border-dashed px-4 py-3"
                >
                    <p class="text-on-surface-muted text-sm">No parameters</p>
                    {#if !locked}
                        <Button variant="secondary" size="sm" onclick={() => openDialog()}>
                            Add parameter
                        </Button>
                    {/if}
                </div>
            {:else}
                <Card padding="none">
                    <ul class="divide-outline m-0 list-none divide-y p-0">
                        {#each params as [name, p], i (name)}
                            <li
                                class="flex items-start gap-1 text-sm {locked
                                    ? ''
                                    : 'hover:bg-surface-sunken pr-2'}"
                            >
                                {#if locked}
                                    <div class="flex-1 px-4 py-2.5 sm:flex sm:gap-4">
                                        {@render summary(name, p)}
                                    </div>
                                {:else}
                                    <button
                                        type="button"
                                        class="focus-visible:ring-ring min-w-0 flex-1 px-4 py-2.5 text-left focus:outline-none focus-visible:ring-2 focus-visible:ring-inset sm:flex sm:gap-4"
                                        onclick={() => openDialog(name)}
                                    >
                                        {@render summary(name, p)}
                                    </button>
                                    <div class="flex shrink-0 items-center py-1.5">
                                        {#if params.length > 1}
                                            <button
                                                type="button"
                                                class={[ICON, i === 0 && "invisible"]}
                                                aria-label="Move {name} up"
                                                onclick={() => move(i, i - 1)}
                                            >
                                                <ArrowUp size={14} />
                                            </button>
                                            <button
                                                type="button"
                                                class={[
                                                    ICON,
                                                    i === params.length - 1 && "invisible",
                                                ]}
                                                aria-label="Move {name} down"
                                                onclick={() => move(i, i + 1)}
                                            >
                                                <ArrowDown size={14} />
                                            </button>
                                        {/if}
                                        <button
                                            type="button"
                                            class="{ICON} hover:text-danger-soft-text"
                                            aria-label="Remove {name}"
                                            onclick={() => remove(name)}
                                        >
                                            <Trash size={14} />
                                        </button>
                                    </div>
                                {/if}
                            </li>
                        {/each}
                    </ul>
                </Card>
            {/if}
        </Overridable>
    </section>

    <ParamDialog
        bind:open={dialogOpen}
        name={editing}
        param={edited}
        taken={params.map(([n]) => n).filter((n) => n !== editing)}
        envOnly={envOnly(form.script)}
        onDone={done}
    />
{/if}
