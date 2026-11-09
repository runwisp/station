<script lang="ts">
    import { Button } from "@runwisp/ui";
    import { Pin, X, RotateCcw } from "@lucide/svelte";
    import { toast } from "@runwisp/ui/utils/toast.svelte.js";
    import { extractErrorMessage } from "@runwisp/ui/utils/error.js";
    import { alreadyReported } from "@runwisp/station-common";
    import { overrideLabel } from "./overrides.js";

    interface Props {
        /** Canonical override field keys (TaskDTO.overriddenFields). */
        fields: string[];
        /**
         * Reset the given override keys to their runwisp.toml value; an empty
         * array resets every field. Resolves once the server confirms (the
         * parent reloads the task).
         */
        onClear: (fields: string[]) => Promise<void>;
    }

    let { fields, onClear }: Props = $props();

    const sorted = $derived(
        [...fields].sort((a, b) => overrideLabel(a).localeCompare(overrideLabel(b))),
    );

    // `busy` is the key being reverted ("" = revert-all) so each chip / the
    // footer button shows its own spinner and the rest disable while in flight.
    let busy = $state<string | null>(null);

    async function clear(keys: string[], marker: string) {
        if (busy !== null) return;
        busy = marker;
        try {
            await onClear(keys);
            toast.success(
                keys.length === 0 ? "Reset all fields to runwisp.toml." : "Reset to runwisp.toml.",
            );
        } catch (err) {
            if (!alreadyReported(err)) toast.error(extractErrorMessage(err, "Failed to reset"));
        } finally {
            busy = null;
        }
    }
</script>

{#if sorted.length > 0}
    <div
        class="border-outline bg-surface text-on-surface-muted flex flex-col gap-3 rounded-md border px-4 py-3 text-sm"
    >
        <div class="flex items-start gap-3">
            <Pin size={18} class="text-on-surface-faint mt-0.5 shrink-0" />
            <div class="space-y-1">
                <p class="text-on-surface font-semibold">
                    {sorted.length} setting{sorted.length === 1 ? "" : "s"} overridden in Station
                </p>
                <p>
                    These keep their Station value when the runner's runwisp.toml changes. Reset one
                    to go back to the TOML value.
                </p>
            </div>
        </div>
        <div class="flex flex-wrap items-center gap-2 pl-8">
            {#each sorted as key (key)}
                <span
                    class="border-outline bg-surface-raised text-on-surface inline-flex items-center gap-1 rounded-full border py-1 pr-1.5 pl-3 text-xs font-medium"
                >
                    {overrideLabel(key)}
                    <button
                        type="button"
                        class="text-on-surface-faint hover:bg-surface-sunken hover:text-on-surface inline-flex h-4 w-4 items-center justify-center rounded-full transition disabled:opacity-50"
                        title="Reset to runwisp.toml"
                        aria-label={`Reset ${overrideLabel(key)} to runwisp.toml`}
                        disabled={busy !== null}
                        onclick={() => clear([key], key)}
                    >
                        <X size={12} />
                    </button>
                </span>
            {/each}
            {#if sorted.length > 1}
                <Button
                    variant="ghost"
                    size="sm"
                    onclick={() => clear([], "")}
                    loading={busy === ""}
                    disabled={busy !== null && busy !== ""}
                >
                    {#snippet icon()}
                        <RotateCcw size={14} />
                    {/snippet}
                    Reset all
                </Button>
            {/if}
        </div>
    </div>
{/if}
