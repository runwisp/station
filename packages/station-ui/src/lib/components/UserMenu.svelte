<script lang="ts">
    import type { Component } from "svelte";
    import { Dropdown, Avatar, Separator } from "@runwisp/ui";

    export interface UserMenuItem {
        label?: string;
        icon?: Component;
        href?: string;
        onClick?: () => void;
        danger?: boolean;
        disabled?: boolean;
        divider?: boolean;
    }

    interface Props {
        user: {
            name: string;
            email?: string;
            avatarUrl?: string;
        };
        items: UserMenuItem[];
        class?: string;
    }

    let { user, items, class: className = "" }: Props = $props();
</script>

<Dropdown items={[]} align="right" class={className}>
    {#snippet trigger()}
        <div class="flex items-center gap-2 rounded-[3px]">
            <Avatar name={user.name} src={user.avatarUrl} size="sm" />
            <span class="text-on-surface hidden text-sm font-medium lg:block">{user.name}</span>
        </div>
    {/snippet}

    <div class="w-56">
        <div class="border-outline-faint border-b px-4 py-3">
            <p class="text-on-surface text-sm font-medium">{user.name}</p>
            {#if user.email}
                <p class="text-on-surface-muted truncate text-xs">{user.email}</p>
            {/if}
        </div>
        <div class="py-1">
            {#each items as item, idx (idx)}
                {#if item.divider}
                    <Separator class="my-1" />
                {:else if item.href}
                    <!-- No href while disabled, so it can't navigate. -->
                    <a
                        href={item.disabled ? undefined : item.href}
                        aria-disabled={item.disabled || undefined}
                        class="
							flex items-center gap-3 px-4 py-2 text-sm
							{item.danger
                            ? 'text-danger-soft-text hover:bg-danger-soft'
                            : 'text-on-surface-muted hover:text-on-surface hover:bevel-neutral'}
							{item.disabled ? 'cursor-not-allowed opacity-50' : ''}
						
						"
                    >
                        {#if item.icon}
                            {@const Icon = item.icon}
                            <Icon size={16} />
                        {/if}
                        {item.label}
                    </a>
                {:else}
                    <button
                        onclick={() => item.onClick?.()}
                        disabled={item.disabled}
                        class="
							flex w-full items-center gap-3 px-4 py-2 text-left text-sm
							{item.danger
                            ? 'text-danger-soft-text hover:bg-danger-soft'
                            : 'text-on-surface-muted hover:text-on-surface hover:bevel-neutral'}
						 disabled:cursor-not-allowed
							disabled:opacity-50
						"
                    >
                        {#if item.icon}
                            {@const Icon = item.icon}
                            <Icon size={16} />
                        {/if}
                        {item.label}
                    </button>
                {/if}
            {/each}
        </div>
    </div>
</Dropdown>
