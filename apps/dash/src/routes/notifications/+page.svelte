<script lang="ts">
    import { Send } from "@lucide/svelte";
    import { PageTitle } from "@runwisp/station-ui";
    import { LinkButton, PageContainer } from "@runwisp/ui";
    import { can } from "#lib/auth/permissions.js";
    import RequireOrg from "#lib/components/RequireOrg.svelte";
    import InboxTab from "./InboxTab.svelte";
    import type { PageData } from "./$types";

    let { data }: { data: PageData } = $props();
    let user = $derived(data.user);
    // Setting up delivery is mostly routing; "Review routing" leads there too.
    let canManage = $derived(can(user?.permissions ?? [], "notifications.manage.rules"));
    // The only way in for custom roles without org.read, whose sidebar has
    // no Settings; the delivery page shows them read-only.
    let canRead = $derived(can(user?.permissions ?? [], "notifications.read"));
</script>

<RequireOrg {user}>
    <PageContainer>
        <PageTitle title="Notifications">
            {#snippet actions()}
                {#if canRead}
                    <LinkButton variant="secondary" size="sm" href="/settings/notifications">
                        {#snippet icon()}<Send size={16} />{/snippet}
                        {canManage ? "Set up delivery" : "Delivery settings"}</LinkButton
                    >
                {/if}
            {/snippet}
        </PageTitle>

        {#if user?.activeOrgId}
            <InboxTab orgId={user.activeOrgId} initial={data.initial} {canManage} />
        {/if}
    </PageContainer>
</RequireOrg>
