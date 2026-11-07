<script lang="ts">
    import { MediaQuery } from "svelte/reactivity";
    import type { Component, Snippet } from "svelte";
    import { X } from "@lucide/svelte";
    import { Logo } from "@runwisp/ui";
    import Wordmark from "./Wordmark.svelte";

    interface NavItem {
        label: string;
        href: string;
        icon?: Component;
        badge?: string | number;
        active?: boolean;
    }

    interface NavGroup {
        label?: string;
        items: NavItem[];
    }

    interface Props {
        navigation?: NavGroup[];
        /** Optional block under the brand, such as the org switcher. */
        header?: Snippet;
        /** Optional block pinned to the bottom, such as version/status. */
        footer?: Snippet;
        /** Mobile drawer open state. Ignored on md+ where the rail is static. */
        open?: boolean;
        onclose?: () => void;
        class?: string;
    }

    let {
        navigation = [],
        header,
        footer,
        open = $bindable(false),
        onclose,
        class: className = "",
    }: Props = $props();

    // Below md the closed drawer only slides off-screen; inert keeps its links
    // out of the tab order. On md+ the rail is static and always usable.
    const desktop = new MediaQuery("min-width: 768px");
</script>

<svelte:window
    onkeydown={(e) => {
        if (open && e.key === "Escape") onclose?.();
    }}
/>

{#if open}
    <button
        type="button"
        aria-label="Close navigation"
        tabindex="-1"
        class="fixed inset-0 z-30 bg-black/40 md:hidden"
        onclick={onclose}
    ></button>
{/if}

<aside
    aria-label="Primary"
    inert={!open && !desktop.current}
    class="border-outline bg-surface-raised fixed inset-y-0 left-0 z-40 flex w-64 flex-col border-r transition-transform duration-150 ease-out md:static md:translate-x-0 {open
        ? 'translate-x-0'
        : '-translate-x-full'} {className}"
>
    <!-- Brand lockup: teal mark + wordmark in body sans (the deliberate sans
         exception in an otherwise mono chrome). -->
    <div
        class="border-outline hover:bg-surface-sunken/50 flex h-[52px] items-center gap-[9px] border-b px-5"
    >
        <a href="/" class="flex flex-1 items-center gap-[9px]">
            <Logo size="md" />
            <Wordmark class="text-[18px]" />
        </a>
        <button
            type="button"
            aria-label="Close navigation"
            class="text-on-surface-muted hover:bg-surface-sunken hover:text-primary rounded-sm p-1 md:hidden"
            onclick={onclose}
        >
            <X size={18} />
        </button>
    </div>

    {#if header}
        <div class="border-outline border-b px-3 py-3">
            {@render header()}
        </div>
    {/if}

    <!-- Navigation -->
    <div class="flex-1 overflow-y-auto px-3 py-5">
        {#each navigation as group, groupIndex (groupIndex)}
            {#if group.label}
                <div
                    class="text-2xs text-on-surface-faint mt-5 mb-2 px-3 font-mono font-medium tracking-[0.16em] uppercase first:mt-0"
                >
                    {group.label}
                </div>
            {/if}
            <nav class="mb-2 space-y-0.5">
                {#each group.items as item (item.label)}
                    {@const Icon = item.icon}
                    {@const external = /^https?:/.test(item.href)}
                    <a
                        href={item.href}
                        aria-current={item.active ? "page" : undefined}
                        target={external ? "_blank" : undefined}
                        rel={external ? "noopener noreferrer" : undefined}
                        class="group flex items-center gap-3 rounded-sm px-3 py-2 font-mono text-sm font-medium {item.active
                            ? 'bg-primary-soft text-primary-soft-text'
                            : 'text-on-surface-muted hover:bg-surface-sunken hover:text-primary'}"
                    >
                        {#if Icon}
                            <Icon
                                size={18}
                                class={item.active
                                    ? "text-primary"
                                    : "text-on-surface-faint group-hover:text-on-surface-muted"}
                            />
                        {/if}
                        <span class="flex-1 truncate">{item.label}</span>
                        {#if item.badge}
                            <span
                                class="text-2xs rounded-full px-2 py-0.5 font-mono {item.active
                                    ? 'bg-primary-soft text-primary-soft-text'
                                    : 'bg-surface-sunken text-on-surface-muted'}"
                            >
                                {item.badge}
                            </span>
                        {/if}
                    </a>
                {/each}
            </nav>
        {/each}
    </div>

    {#if footer}
        <div class="border-outline border-t px-4 py-3">
            {@render footer()}
        </div>
    {/if}
</aside>
