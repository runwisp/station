<script lang="ts">
    import RequireOrg from "#lib/components/RequireOrg.svelte";
    import UsageExplorer from "#lib/usage/UsageExplorer.svelte";
    import { PageTitle } from "@runwisp/station-ui";
    import { PageContainer } from "@runwisp/ui";
    import type { PageData } from "./$types";

    let { data }: { data: PageData } = $props();
</script>

<RequireOrg user={data.user}>
    <PageContainer>
        <PageTitle title="Resources" />
        <UsageExplorer orgId={data.user!.activeOrgId!} />
    </PageContainer>
</RequireOrg>
