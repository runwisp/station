<script lang="ts">
    import { PageTitle } from "@runwisp/station-ui";
    import { PageContainer } from "@runwisp/ui";
    import { can } from "#lib/auth/permissions.js";
    import RequireOrg from "#lib/components/RequireOrg.svelte";
    import InboxTab from "#lib/notifications/InboxTab.svelte";
    import type { PageData } from "./$types";

    let { data }: { data: PageData } = $props();
    let user = $derived(data.user);
    // The empty inbox offers the rules to those who can change them.
    let canManage = $derived(can(user?.permissions ?? [], "notifications.manage.rules"));
</script>

<RequireOrg {user}>
    <PageContainer>
        <PageTitle title="Notifications" />

        {#if user?.activeOrgId}
            <InboxTab orgId={user.activeOrgId} initial={data.initial} {canManage} />
        {/if}
    </PageContainer>
</RequireOrg>
