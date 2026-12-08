<script lang="ts">
    import { goto } from "$app/navigation";
    import { apiClient } from "#lib/api/client.js";
    import type { makeNavigation } from "#lib/navigation.js";
    import { Link, ThemeToggle } from "@runwisp/ui";
    import { OrganizationSelect, Sidebar } from "@runwisp/station-ui";
    import type { DashUser } from "../../routes/+layout.js";

    let {
        user,
        navigation,
        open = $bindable(false),
        selectedOrgId = $bindable(""),
    }: {
        user: DashUser;
        navigation: ReturnType<typeof makeNavigation>;
        open?: boolean;
        selectedOrgId?: string;
    } = $props();

    // The org switcher lists one page of search results, loaded when it opens.
    let orgResults = $state<{ id: string; name: string }[]>([]);
    let orgSearchSeq = 0;
    let orgSearchTimer: ReturnType<typeof setTimeout> | undefined;
    function searchOrgs(q: string) {
        clearTimeout(orgSearchTimer);
        orgSearchTimer = setTimeout(async () => {
            const seq = ++orgSearchSeq;
            const res = await apiClient.GET("/api/v1/me/orgs", {
                params: { query: { q: q.trim() || undefined, limit: 20 } },
            });
            if (seq === orgSearchSeq && res.data) orgResults = res.data.orgs;
        }, 150);
    }
</script>

<Sidebar {navigation} bind:open onclose={() => (open = false)}>
    {#snippet header()}
        {#if user.activeOrgId}
            <OrganizationSelect
                bind:selectedId={selectedOrgId}
                selected={{ id: user.activeOrgId, name: user.activeOrgName ?? "" }}
                organizations={orgResults}
                onSearch={searchOrgs}
                onCreate={() => goto("/onboarding?create")}
            />
        {/if}
    {/snippet}
    {#snippet footer()}
        <!-- Help sits here, out of the way of the pages people work in. -->
        <div class="mb-2 flex items-center gap-3 text-xs">
            <!-- The header drops it on phones. -->
            <div class="md:hidden"><ThemeToggle /></div>
            <Link href="/docs" variant="muted" underline="none">Docs</Link>
            <Link href="/api-docs/" variant="muted" underline="none">API</Link>
            <Link
                href="https://github.com/runwisp/station/issues"
                external
                variant="muted"
                underline="none">Support</Link
            >
        </div>
        <div class="flex items-center gap-1.5 font-mono text-2xs text-on-surface-faint">
            <span>© {new Date().getFullYear()} RunWisp</span>
            <span>·</span>
            <!-- The station's release version (buildinfo). -->
            {#if user.version}
                <span>{user.version}</span>
                <span>·</span>
            {/if}
            {#if user.instance.latestVersion}
                <Link
                    href="https://github.com/runwisp/station/releases/latest"
                    external
                    underline="none">{user.instance.latestVersion} available</Link
                >
                <span>·</span>
            {/if}
            {#if user.instance.licensee}
                <span class="truncate">Licensed to {user.instance.licensee}</span>
            {:else}
                <Link href="/docs/license" variant="muted" underline="none">License</Link>
            {/if}
        </div>
    {/snippet}
</Sidebar>
