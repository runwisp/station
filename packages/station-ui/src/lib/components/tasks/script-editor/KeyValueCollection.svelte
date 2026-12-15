<script lang="ts">
    import { Plus, Trash } from "@lucide/svelte";
    import { Button, Input } from "@runwisp/ui";

    export type KeyValue = { key: string; value: string };

    interface Props {
        value?: KeyValue[];
        label?: string;
        hint?: string;
        keyPlaceholder?: string;
        valuePlaceholder?: string;
        readonly?: boolean;
        class?: string;
        emptyText?: string;
    }

    let {
        value = $bindable<KeyValue[]>([]),
        label,
        hint,
        keyPlaceholder = "Key",
        valuePlaceholder = "Value",
        readonly = false,
        class: className = "",
        emptyText = "No entries yet.",
    }: Props = $props();

    function addRow() {
        value = [...value, { key: "", value: "" }];
    }

    function removeRow(index: number) {
        value = value.filter((_, i) => i !== index);
    }
</script>

<div class="space-y-2 {className}">
    {#if label}
        <div class="flex items-center justify-between gap-3">
            <div class="text-on-surface text-sm font-medium">{label}</div>
            {#if !readonly}
                <Button variant="secondary" size="sm" onclick={addRow}>
                    {#snippet icon()}<Plus size={16} />{/snippet}
                    Add
                </Button>
            {/if}
        </div>
    {/if}

    {#if value.length === 0}
        <p class="text-on-surface-muted text-sm">{emptyText}</p>
    {:else}
        <div class="space-y-2">
            {#each value as row, i (i)}
                <div class="grid grid-cols-[1fr_1fr_40px] gap-2">
                    <Input
                        placeholder={keyPlaceholder}
                        aria-label={keyPlaceholder}
                        disabled={readonly}
                        value={row.key}
                        oninput={(e) => {
                            const next = [...value];
                            next[i] = {
                                ...next[i],
                                key: (e.currentTarget as HTMLInputElement).value,
                            };
                            value = next;
                        }}
                    />
                    <Input
                        placeholder={valuePlaceholder}
                        aria-label={row.key ? `Value of ${row.key}` : valuePlaceholder}
                        disabled={readonly}
                        value={row.value}
                        oninput={(e) => {
                            const next = [...value];
                            next[i] = {
                                ...next[i],
                                value: (e.currentTarget as HTMLInputElement).value,
                            };
                            value = next;
                        }}
                    />
                    {#if readonly}
                        <div></div>
                    {:else}
                        <button
                            type="button"
                            class="bevel-neutral text-on-surface-muted hover:bevel-danger-soft-text hover:text-danger-soft-text inline-flex h-10 w-10 items-center justify-center rounded-[3px]"
                            title="Remove"
                            aria-label={row.key ? `Remove ${row.key}` : "Remove"}
                            onclick={() => removeRow(i)}
                        >
                            <Trash size={16} />
                        </button>
                    {/if}
                </div>
            {/each}
        </div>
    {/if}

    {#if hint}
        <p class="text-on-surface-muted text-sm">{hint}</p>
    {/if}
</div>
