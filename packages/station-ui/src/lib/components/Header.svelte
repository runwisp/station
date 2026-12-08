<script lang="ts">
    import type { Snippet } from "svelte";
    import { Menu, Settings, User, LogOut } from "@lucide/svelte";
    import { Breadcrumb, ThemeToggle } from "@runwisp/ui";
    import UserMenu, { type UserMenuItem } from "./UserMenu.svelte";
    import { pageTrail } from "../page-trail.svelte.js";

    interface Props {
        user?: {
            name: string;
            email?: string;
            avatarUrl?: string;
        };
        userMenuItems?: UserMenuItem[];
        onMenuToggle?: () => void;
        actions?: Snippet;
        /** The search field, between the trail and the actions. */
        search?: Snippet;
        children?: Snippet;
        class?: string;
    }

    let {
        user,
        userMenuItems,
        onMenuToggle,
        actions,
        search,
        children,
        class: className = "",
    }: Props = $props();

    const defaultUserMenuItems: UserMenuItem[] = [
        { label: "Settings", icon: Settings, href: "/settings" },
        { label: "Profile", icon: User, href: "/profile" },
        { divider: true },
        { label: "Sign out", icon: LogOut, danger: true },
    ];

    const resolvedUserMenuItems = $derived(userMenuItems ?? defaultUserMenuItems);
</script>

<!-- A frosted card (DESIGN.md "App shell"): the layout floats it over the
     page scroller, so the page scrolls up under the glass. Flush with a
     bottom hairline on phones, a borderless card inset from the window edges
     from md; the layout's backing under it casts its lift. -->
<header
    class="frost frost-raised md:shadow-card-edge flex h-[52px] shrink-0 items-center justify-between gap-4 border-b px-4 md:rounded-[3px] md:border-0 lg:px-6 {className}"
>
    <!-- Left: mobile menu + section -->
    <div class="flex min-w-0 items-center gap-3">
        {#if onMenuToggle}
            <button
                onclick={onMenuToggle}
                class="text-on-surface-muted hover:text-on-surface hover:bevel-neutral -ml-2 rounded-[3px] p-2 md:hidden"
                aria-label="Toggle menu"
            >
                <Menu size={20} />
            </button>
        {/if}
        <!-- A detail page's trail (it starts with the section). Section pages
             name themselves in their own heading, so nothing here repeats it.
             One line that scrolls sideways on a phone. -->
        {#if pageTrail.items.length > 0}
            <div class="min-w-0 [scrollbar-width:none] overflow-x-auto [&_ol]:w-max">
                <Breadcrumb items={pageTrail.items} />
            </div>
        {/if}
    </div>

    {#if search}
        <div class="flex min-w-0 justify-end md:min-w-[22rem] md:flex-1 md:justify-center">
            {@render search()}
        </div>
    {/if}

    <!-- Right: page actions, theme, user -->
    <div class="flex shrink-0 items-center gap-2 sm:gap-3">
        {#if actions}
            {@render actions()}
        {:else if children}
            {@render children()}
        {/if}

        <ThemeToggle />

        {#if user}
            <UserMenu {user} items={resolvedUserMenuItems} />
        {/if}
    </div>
</header>
