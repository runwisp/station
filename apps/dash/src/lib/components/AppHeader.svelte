<script lang="ts">
    import { goto } from "$app/navigation";
    import { page } from "$app/state";
    import { can, canSearchLogs, missingToConnectRunner } from "#lib/auth/permissions.js";
    import { TopSearchResults, type SearchScope } from "#lib/top-search.svelte.js";
    import { logSearchFor } from "#lib/log-search.js";
    import NotificationBell from "#lib/components/NotificationBell.svelte";
    import { Button, Dropdown } from "@runwisp/ui";
    import { Header, TopSearch } from "@runwisp/station-ui";
    import { LogOut, Plug, Plus, UserRound } from "@lucide/svelte";
    import type { DashUser } from "../../routes/+layout.js";

    let {
        user,
        busy,
        searchScope,
        canSeeNotifications,
        onClearScope,
        onMenuToggle,
        onSignOut,
    }: {
        user: DashUser;
        busy: boolean;
        searchScope: SearchScope | null;
        canSeeNotifications: boolean;
        onClearScope: () => void;
        onMenuToggle: () => void;
        onSignOut: () => void;
    } = $props();

    const results = new TopSearchResults();

    // The Overview's create buttons, by permission.
    const createActions = $derived(
        [
            !missingToConnectRunner(user.permissions) && {
                label: "Connect runner",
                href: "/runners/connect",
                icon: Plug,
                primary: false,
            },
            can(user.permissions, "tasks.manage.create") && {
                label: "New task",
                href: "/tasks/new",
                icon: Plus,
                primary: true,
            },
        ].filter((a) => a !== false),
    );

    const userMenuItems = [
        { label: "Profile", icon: UserRound, href: "/profile" },
        { divider: true },
        { label: "Sign out", icon: LogOut, onClick: () => onSignOut() },
    ];
</script>

<Header
    user={{ name: user.name ?? user.email, email: user.email, avatarUrl: user.image }}
    {userMenuItems}
    {onMenuToggle}
>
    {#snippet search()}
        <!-- The search page has its own box for the query. -->
        {#if !page.url.pathname.startsWith("/logs/search")}
            <TopSearch
                scope={searchScope}
                {onClearScope}
                logs={canSearchLogs(user.permissions)}
                tasks={results.tasks}
                runners={results.runners}
                onQuery={(q) => results.query(q, user.activeOrgId, user.permissions)}
                onSearchLogs={(q, scoped) => goto(logSearchFor(q, scoped ? searchScope : null))}
                onPick={(href) => goto(href)}
            />
        {/if}
    {/snippet}
    {#snippet actions()}
        <div class="flex items-center gap-2">
            {#if page.url.pathname === "/" && createActions.length > 0}
                <!-- Below lg, one + menu, so the title keeps its room. -->
                <Dropdown
                    class="lg:hidden"
                    triggerLabel="Create"
                    items={createActions.map((a) => ({
                        label: a.label,
                        icon: a.icon,
                        onClick: () => goto(a.href),
                        disabled: busy,
                    }))}
                >
                    {#snippet trigger()}<Plus size={18} />{/snippet}
                </Dropdown>
                <div class="hidden items-center gap-2 lg:flex">
                    {#each createActions as a (a.href)}
                        <Button
                            variant={a.primary ? "primary" : "secondary"}
                            size="sm"
                            disabled={busy}
                            title={a.primary ? undefined : a.label}
                            onclick={() => goto(a.href)}
                        >
                            {#snippet icon()}<a.icon size={16} />{/snippet}
                            <!-- Just the icon where a small laptop has no room for
                                 both labels and the search field. -->
                            <span class={a.primary ? "" : "xl:max-[87rem]:sr-only"}>{a.label}</span>
                        </Button>
                    {/each}
                </div>
            {/if}
            {#if canSeeNotifications}
                <NotificationBell />
            {/if}
        </div>
    {/snippet}
</Header>
