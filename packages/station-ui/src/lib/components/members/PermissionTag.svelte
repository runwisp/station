<script lang="ts">
    import { Lock, X as XIcon } from "@lucide/svelte";
    import { permissionLabel } from "@runwisp/station-common";

    interface Props {
        permission: string;
        customPermissions: string[];
        onRemove: (p: string) => void;
    }

    let { permission, customPermissions, onRemove }: Props = $props();

    let isCustom = $derived(customPermissions.includes(permission));
    let isWildcard = $derived(permission.includes("*"));

    let displayLabel = $derived(permissionLabel(permission));
    let tooltip = $derived(displayLabel !== permission ? permission : undefined);
</script>

<div
    title={tooltip}
    class="
    inline-flex items-center gap-1.5 rounded-[3px] border px-2.5 py-1 text-sm font-medium
    {isCustom
        ? 'text-warning-soft-text bevel-warning-soft-text border-transparent'
        : isWildcard
          ? 'text-primary-soft-text bevel-primary-soft-text border-transparent'
          : 'border-outline bg-surface-raised text-on-surface shadow-sm'}
"
>
    {#if isWildcard}<Lock size={12} class="opacity-50" />{/if}
    {displayLabel}

    {#if isCustom}
        <button
            type="button"
            aria-label={`Remove ${displayLabel}`}
            onclick={() => onRemove(permission)}
            class="text-warning-soft-text hover:text-warning ml-1"
        >
            <XIcon size={14} />
        </button>
    {/if}
</div>
