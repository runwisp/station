<!--
  Wraps a form field of a task. On a runwisp.toml task with any of its
  override keys pinned, it says so under the field and offers the reset to
  the TOML value. With several runners picked whose values differ, the field
  shows "Mixed": each value with its runners (a click picks those runners),
  and "Set one value" to give them all the same. Renders just the field when
  there is no override context (create page).
-->
<script lang="ts">
    import { toastFailure } from "../../utils/toast-failure.js";
    import type { Snippet } from "svelte";
    import { Pin, RotateCcw } from "@lucide/svelte";
    import { FormField } from "@runwisp/ui";
    import { formatTomlValue, getTaskOverrides, overrideLabel } from "./overrides.js";
    import { FIELD_KEYS, type FieldKey } from "./runner-edits.js";

    let {
        field,
        label,
        children,
        class: className = "",
    }: {
        field: string | string[];
        /** What "Mixed" calls the field; its keys' labels by default. */
        label?: string;
        children: Snippet;
        class?: string;
    } = $props();

    const overrides = getTaskOverrides();
    const keys = $derived(Array.isArray(field) ? field : [field]);
    const pinned = $derived(overrides ? keys.filter((k) => overrides.fields.includes(k)) : []);

    const scope = $derived(overrides?.scope);
    const formKeys = $derived(
        keys.filter((k): k is FieldKey => FIELD_KEYS.includes(k as FieldKey)),
    );
    const groups = $derived(
        scope && scope.selected.length > 1 && formKeys.length > 0
            ? scope.drafts.groups(formKeys, scope.selected)
            : [],
    );
    const text = (values: unknown[]) =>
        values
            .map((v, i) => formatTomlValue(formKeys[i], v) ?? "not set")
            // "none" only where it is the whole value: no parameters, say.
            .filter((t, i) => i === 0 || t !== "none")
            .join(", ");

    // The value a reset returns to, when the server knows it (one key per
    // field; a multi-key field shows the first it has).
    const tomlValue = $derived(
        pinned.map((k) => formatTomlValue(k, overrides?.values[k])).find((v) => v !== undefined),
    );

    let busy = $state(false);

    async function reset() {
        if (!overrides?.reset || busy) return;
        busy = true;
        try {
            await overrides.reset(pinned);
        } catch (err) {
            toastFailure(err, "Failed to reset");
        } finally {
            busy = false;
        }
    }
</script>

{#if groups.length > 1}
    <FormField label={label ?? formKeys.map(overrideLabel).join(" and ")}>
        <div class="flex flex-wrap items-center gap-1.5 text-sm">
            <span class="text-on-surface-muted mr-1">Mixed:</span>
            {#each groups as g (g.runners.join())}
                <button
                    type="button"
                    class="border-outline text-on-surface-muted hover:text-on-surface flex max-w-full min-w-0 items-center gap-1.5 rounded-[3px] border px-2 py-0.5 {g.edited
                        ? 'border-primary'
                        : ''}"
                    title="Pick {g.runners.join(', ')}: {text(g.values)}"
                    onclick={() => scope?.select(g.runners)}
                >
                    <span class="text-on-surface shrink-0 font-mono">{g.runners.join(", ")}</span>
                    <span class="min-w-0 truncate font-mono">{text(g.values)}</span>
                    {#if g.edited}<span
                            class="bg-warning-surface h-1.5 w-1.5 shrink-0 rounded-full"
                            aria-label="Unsaved edits"
                        ></span>{/if}
                </button>
            {/each}
            {#if !scope?.readonly}
                <button
                    type="button"
                    class="text-primary ml-1 text-xs font-medium hover:underline"
                    title="Give every picked runner {scope?.selected[0]}'s value, then edit it"
                    onclick={() => scope?.drafts.copy(formKeys, scope.selected, scope.selected[0])}
                >
                    Set one value
                </button>
            {/if}
        </div>
    </FormField>
{:else}
    <div class={className}>
        {@render children()}
        {#if pinned.length > 0}
            <div class="text-warning-soft-text mt-1.5 flex items-center gap-1.5 text-xs">
                <Pin size={12} class="shrink-0" />
                <span>Overridden in Station</span>
                {#if tomlValue !== undefined}
                    <span class="text-on-surface-muted min-w-0 truncate" title={tomlValue}>
                        · runwisp.toml: <span class="font-mono">{tomlValue}</span>
                    </span>
                {/if}
                {#if overrides?.reset}
                    <button
                        type="button"
                        class="text-primary inline-flex items-center gap-1 font-medium hover:underline disabled:opacity-50"
                        disabled={busy}
                        onclick={reset}
                    >
                        <RotateCcw size={11} /> Reset to runwisp.toml
                    </button>
                {/if}
            </div>
        {/if}
    </div>
{/if}
