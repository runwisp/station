<!--
  Wraps a form field of a runwisp.toml task. When any of its override keys is
  pinned, it says so under the field and offers the reset to the TOML value.
  Renders just the field when there is no override context (create page,
  Station tasks).
-->
<script lang="ts">
    import type { Snippet } from "svelte";
    import { Pin, RotateCcw } from "@lucide/svelte";
    import { toast } from "@runwisp/ui/utils/toast.svelte.js";
    import { extractErrorMessage } from "@runwisp/ui/utils/error.js";
    import { alreadyReported } from "@runwisp/station-common";
    import { formatTomlValue, getTaskOverrides } from "./overrides.js";

    let {
        field,
        children,
        class: className = "",
    }: { field: string | string[]; children: Snippet; class?: string } = $props();

    const overrides = getTaskOverrides();
    const pinned = $derived.by(() => {
        const keys = Array.isArray(field) ? field : [field];
        return overrides ? keys.filter((k) => overrides.fields.includes(k)) : [];
    });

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
            toast.success("Reset to the runwisp.toml value.");
        } catch (err) {
            if (!alreadyReported(err)) toast.error(extractErrorMessage(err, "Failed to reset"));
        } finally {
            busy = false;
        }
    }
</script>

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
