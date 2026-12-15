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
        class="scrim fixed inset-0 z-30 md:hidden"
        onclick={onclose}
    ></button>
{/if}

<aside
    aria-label="Primary"
    inert={!open && !desktop.current}
    class="bg-surface-raised fixed inset-y-0 left-0 isolate z-40 flex w-64 flex-col transition-transform duration-150 ease-out md:relative md:isolation-auto md:z-auto md:translate-x-0 md:bg-transparent {open
        ? 'translate-x-0'
        : '-translate-x-full'} {className}"
>
    <!-- The page is cards on the page tone (DESIGN.md "App shell"): no rule
         beside the sidebar. The brand is a frost card level with the page
         header, sticky at the top of the nav scroller so the nav scrolls
         under it; the scrollbar stays hidden, as a lone track would read as a
         grey stripe with no border beside it. -->
    <!-- An opaque card backing under the scroller, where the brand sits:
         through the glass it shows as a plain card, and nav that scrolls in
         passes over it and shows blurred. It also casts the brand's lift,
         which the scroller would clip at the sidebar's edge. -->
    <div
        aria-hidden="true"
        class="bg-surface-raised md:lift absolute inset-x-2 top-2 -z-10 hidden h-[52px] rounded-[3px] md:z-auto md:block"
    ></div>
    <div
        class="relative z-10 flex flex-1 [scrollbar-width:none] flex-col overflow-y-auto md:[--rw-shadow-card:var(--rw-shadow-card-edge)]"
    >
        <div class="sticky top-0 z-10 md:px-2 md:pt-2">
            <!-- Brand lockup: teal mark + wordmark in body sans (the deliberate
                 sans exception in an otherwise mono chrome). -->
            <div
                class="frost frost-sidebar md:shadow-card flex h-[52px] items-center gap-[9px] border-b px-5 md:rounded-[3px] md:border-0 md:px-3"
            >
                <a href="/" class="flex flex-1 items-center gap-2">
                    <!-- 28px mark, matching the website nav. Logo's md is 24px
                         in the pinned @runwisp/ui; the child selector out-ranks
                         its w-6/h-6 regardless of class order. Drop the wrapper
                         once the pin has md = 28px. -->
                    <span class="inline-flex size-7 [&>span]:size-full">
                        <Logo size="md" />
                    </span>
                    <Wordmark class="text-[20px]" />
                </a>
                <button
                    type="button"
                    aria-label="Close navigation"
                    class="text-on-surface-muted hover:text-on-surface hover:bevel-neutral rounded-[3px] p-1 md:hidden"
                    onclick={onclose}
                >
                    <X size={18} />
                </button>
            </div>
        </div>

        {#if header}
            <div class="px-2 pt-4">
                {@render header()}
            </div>
        {/if}

        <div class="px-2 pt-4 pb-6">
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
                            class="group flex items-center gap-3 rounded-[3px] px-3 py-2 font-mono text-sm font-medium {item.active
                                ? 'text-primary-soft-text bevel-primary'
                                : 'text-on-surface-muted hover:text-primary hover:bevel-neutral'}"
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
                                    class="text-2xs rounded-[3px] px-2 py-0.5 font-mono {item.active
                                        ? 'text-primary-soft-text bevel-primary'
                                        : 'text-on-surface-muted bevel-neutral'}"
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
            <div class="mt-auto px-5 pt-3 pb-4">
                {@render footer()}
            </div>
        {/if}
    </div>
</aside>
