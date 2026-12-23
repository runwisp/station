<script lang="ts">
    import type { Snippet } from "svelte";
    import { Menu } from "@lucide/svelte";
    import { Breadcrumb, ThemeToggle } from "@runwisp/ui";
    import UserMenu, { type UserMenuItem } from "./UserMenu.svelte";
    import { pageStrip, pageTrail } from "../page-trail.svelte.js";

    interface Props {
        user: {
            name: string;
            email?: string;
            avatarUrl?: string;
        };
        userMenuItems: UserMenuItem[];
        onMenuToggle?: () => void;
        actions?: Snippet;
        /** The search field, between the trail and the actions. */
        search?: Snippet;
    }

    let { user, userMenuItems, onMenuToggle, actions, search }: Props = $props();
</script>

<!-- A frosted card (DESIGN.md "App shell"): the layout floats it over the
     page scroller, so the page scrolls up under the glass. Flush with a
     bottom hairline on phones, a borderless card inset from the window edges
     from md; the layout's backing under it casts its lift. -->
<header
    class="frost frost-raised md:shadow-card-edge flex shrink-0 flex-col border-b md:rounded-[3px] md:border-0"
>
    <!-- From xl the search field starts a third in on every page. It gives up
         width, not its place, to Overview's actions; only a trail too long for
         its third moves it. -->
    <div
        class="flex h-[52px] items-center justify-between gap-4 px-4 lg:px-6 xl:grid xl:grid-cols-[minmax(33.3%,max-content)_minmax(12rem,1fr)_auto]"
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
            <!-- The page's trail: a section page's title, or a detail page's
             path starting with its section. One line that scrolls sideways
             on a phone. -->
            {#if pageTrail.items.length > 0}
                <!-- The last crumb is the page itself: it reads as the title.
                     Under lg a detail page keeps just its parent, as a back
                     arrow (the name stays for screen readers), and itself, so
                     the title gets the width; a title too long still ends in
                     an ellipsis rather than a clipped word. -->
                <div
                    class="min-w-0 [scrollbar-width:none] overflow-x-auto [&_li:last-child]:font-bold max-lg:[&_li:last-child]:min-w-0 max-lg:[&_li:last-child_span_span]:truncate max-lg:[&_li:last-child>span]:min-w-0 max-lg:[&_li:not(:nth-last-child(-n+2))]:hidden max-lg:[&_li:nth-last-child(2)_a]:before:content-['←'] max-lg:[&_li:nth-last-child(2)_span]:sr-only max-lg:[&_li>svg]:hidden lg:[&_ol]:w-max"
                >
                    <Breadcrumb items={pageTrail.items} />
                </div>
            {/if}
        </div>

        {#if search}
            <div class="flex min-w-0 justify-end xl:max-w-md xl:justify-start">
                {@render search()}
            </div>
        {/if}

        <!-- Right: theme, user -->
        <div class="flex shrink-0 items-center gap-2 sm:gap-3 xl:col-start-3 xl:justify-self-end">
            {@render actions?.()}

            <!-- Phones get it in the sidebar drawer: the title needs the room. -->
            <div class="hidden md:block"><ThemeToggle /></div>

            <UserMenu {user} items={userMenuItems} />
        </div>
    </div>
    <!-- A detail page's strip joins this card (publishStrip). -->
    {@render pageStrip.strip?.()}
</header>
