<script lang="ts">
    import type { Snippet } from "svelte";
    import { Menu, Settings, User, LogOut } from "@lucide/svelte";
    import { Breadcrumb, ThemeToggle } from "@runwisp/ui";
    import UserMenu, { type UserMenuItem } from "./UserMenu.svelte";
    import { pageActions, pageStrip, pageTrail } from "../page-trail.svelte.js";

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
    class="frost frost-raised md:shadow-card-edge flex shrink-0 flex-col border-b md:rounded-[3px] md:border-0 {className}"
>
    <div class="flex h-[52px] items-center justify-between gap-4 px-4 lg:px-6">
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
            <!-- The page's trail: a section page's title, or a detail page's
             path starting with its section. One line that scrolls sideways
             on a phone. -->
            {#if pageTrail.items.length > 0}
                <!-- The last crumb is the page itself: it reads as the title. -->
                <div
                    class="min-w-0 [scrollbar-width:none] overflow-x-auto [&_li:last-child]:font-bold [&_ol]:w-max"
                >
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
            {@render pageActions.actions?.()}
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
    </div>
    <!-- A detail page's strip joins this card (publishStrip). -->
    {@render pageStrip.strip?.()}
</header>
