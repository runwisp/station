<script lang="ts">
    import { CircleCheck } from "@lucide/svelte";
    import type { Role, RoleId } from "./utils.js";

    interface Props {
        role: Role;
        currentRoles: RoleId[];
        onToggle: (id: RoleId) => void;
    }

    let { role, currentRoles, onToggle }: Props = $props();

    let isSelected = $derived(currentRoles.includes(role.id));
</script>

<button
    type="button"
    aria-pressed={isSelected}
    class="
        relative flex w-full cursor-pointer flex-col rounded-md border p-4 text-left transition-all
        {isSelected
        ? 'border-primary bg-primary-soft/50'
        : 'border-outline hover:border-outline-hover hover:bg-surface-sunken'}
    "
    onclick={() => onToggle(role.id)}
>
    <div class="{role.description ? 'mb-1' : ''} flex items-center justify-between">
        <span class="text-on-surface font-semibold {isSelected ? 'text-primary-soft-text' : ''}"
            >{role.name}</span
        >
        {#if isSelected}
            <CircleCheck size={18} class="text-primary" />
        {/if}
    </div>
    {#if role.description}
        <p class="text-xs {isSelected ? 'text-primary-soft-text' : 'text-on-surface-muted'}">
            {role.description}
        </p>
    {/if}
</button>
