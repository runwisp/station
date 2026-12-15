<script lang="ts">
    import {
        ChevronDown,
        ChevronRight,
        Pencil,
        Zap,
        Pin,
        PinOff,
        Trash,
        RotateCcw,
    } from "@lucide/svelte";
    import { Toggle, Textarea, Button } from "@runwisp/ui";
    import type { DockerfileBlock } from "../../container/types.js";

    interface Props {
        block: DockerfileBlock;
        readonly?: boolean;
        onToggle?: (enabled: boolean) => void;
        onEdit?: (dockerfile: string) => void;
        onPin?: () => void;
        onUnpin?: () => void;
        onRemove?: () => void;
        onReset?: () => void;
    }

    let {
        block,
        readonly = false,
        onToggle,
        onEdit,
        onPin,
        onUnpin,
        onRemove,
        onReset,
    }: Props = $props();

    let expanded = $state(false);
    let editing = $state(false);
    let editValue = $state("");

    $effect(() => {
        if (!editing) editValue = block.dockerfile;
    });

    function handleToggle(checked: boolean) {
        onToggle?.(checked);
    }

    function startEdit() {
        editValue = block.dockerfile;
        editing = true;
        expanded = true;
    }

    function commitEdit() {
        onEdit?.(editValue);
        editing = false;
    }

    function cancelEdit() {
        editValue = block.dockerfile;
        editing = false;
    }

    const staleLabel = $derived(block.autoDetected && block.reason.includes("no longer detected"));
</script>

<div
    class="rounded-[3px] border {staleLabel
        ? 'bevel-warning-soft-text border-transparent'
        : block.enabled
          ? 'border-outline bg-surface-raised'
          : 'border-outline-faint bg-surface'} {block.enabled ? '' : 'opacity-60'}"
>
    <div class="flex items-center gap-3 px-3 py-2.5">
        <Toggle checked={block.enabled} size="sm" disabled={readonly} onchange={handleToggle} />

        <button
            type="button"
            class="text-on-surface-muted hover:text-on-surface flex items-center gap-1"
            aria-label={`${expanded ? "Collapse" : "Expand"} ${block.label}`}
            aria-expanded={expanded}
            onclick={() => (expanded = !expanded)}
        >
            {#if expanded}
                <ChevronDown size={14} />
            {:else}
                <ChevronRight size={14} />
            {/if}
        </button>

        <div class="min-w-0 flex-1">
            <div class="flex items-center gap-2">
                <span class="text-on-surface truncate text-sm font-medium">{block.label}</span>

                {#if block.autoDetected}
                    <span
                        class="text-warning-soft-text bevel-warning-soft-text inline-flex items-center gap-1 rounded-[3px] border border-transparent px-1.5 py-0.5 text-[10px] font-medium"
                    >
                        <Zap size={10} />
                        Auto
                    </span>
                {/if}

                {#if block.pinned}
                    <span
                        class="border-outline bg-surface-sunken text-on-surface-muted inline-flex items-center gap-1 rounded-[3px] border px-1.5 py-0.5 text-[10px] font-medium"
                    >
                        <Pin size={10} />
                        Pinned
                    </span>
                {/if}

                {#if block.modified}
                    <span
                        class="text-info-soft-text bevel-info-soft-text rounded-[3px] border border-transparent px-1.5 py-0.5 text-[10px] font-medium"
                    >
                        Edited
                    </span>
                {/if}

                {#if staleLabel}
                    <span
                        class="text-warning-soft-text bevel-warning-soft-text rounded-[3px] border border-transparent px-1.5 py-0.5 text-[10px] font-medium"
                    >
                        Stale
                    </span>
                {/if}
            </div>

            <div class="text-on-surface-muted mt-0.5 truncate text-xs">{block.reason}</div>
        </div>

        <div class="flex shrink-0 items-center gap-1">
            {#if !readonly && !editing}
                <button
                    type="button"
                    class="text-on-surface-faint hover:bevel-neutral hover:text-on-surface rounded-[3px] p-1"
                    title="Edit Dockerfile instruction"
                    onclick={startEdit}
                >
                    <Pencil size={14} />
                </button>

                {#if block.autoDetected}
                    <button
                        type="button"
                        class="rounded-[3px] p-1 {block.pinned
                            ? 'text-primary bevel-primary'
                            : 'text-on-surface-faint hover:bevel-neutral hover:text-on-surface'}"
                        title={block.pinned
                            ? "Unpin (allow auto-removal)"
                            : "Pin (prevent auto-removal)"}
                        onclick={() => (block.pinned ? onUnpin?.() : onPin?.())}
                    >
                        {#if block.pinned}
                            <PinOff size={14} />
                        {:else}
                            <Pin size={14} />
                        {/if}
                    </button>
                {/if}

                {#if block.modified}
                    <button
                        type="button"
                        class="text-on-surface-faint hover:bevel-warning-soft-text hover:text-warning-soft-text rounded-[3px] p-1"
                        title="Reset to auto-generated"
                        onclick={() => onReset?.()}
                    >
                        <RotateCcw size={14} />
                    </button>
                {/if}

                {#if !block.autoDetected || staleLabel}
                    <button
                        type="button"
                        class="text-on-surface-faint hover:bevel-danger-soft-text hover:text-danger-soft-text rounded-[3px] p-1"
                        title="Remove block"
                        onclick={() => onRemove?.()}
                    >
                        <Trash size={14} />
                    </button>
                {/if}
            {/if}
        </div>
    </div>

    {#if expanded}
        <div class="border-outline-faint border-t px-3 py-2">
            {#if editing}
                <div class="space-y-2">
                    <Textarea
                        rows={Math.max(2, block.dockerfile.split("\n").length + 1)}
                        bind:value={editValue}
                    />
                    <div class="flex items-center justify-end gap-2">
                        <Button variant="secondary" size="sm" onclick={cancelEdit}>Cancel</Button>
                        <Button variant="primary" size="sm" onclick={commitEdit}>Apply</Button>
                    </div>
                </div>
            {:else}
                <pre
                    class="text-on-surface-muted font-mono text-xs break-all whitespace-pre-wrap">{block.dockerfile}</pre>
            {/if}
        </div>
    {/if}
</div>
