<script lang="ts">
    import { PageContainer, PageHeader, Tabs } from "@runwisp/ui";
    import { publishTrail } from "@runwisp/station-ui";
    import { page } from "$app/state";
    import { goto } from "$app/navigation";
    import { MailCheck, Radio } from "@lucide/svelte";
    import { can } from "#lib/auth/permissions.js";
    import RequireOrg from "#lib/components/RequireOrg.svelte";
    import ChannelsTab from "./ChannelsTab.svelte";
    import RoutingTab from "./RoutingTab.svelte";
    import type { PageData } from "./$types";

    let { data }: { data: PageData } = $props();
    publishTrail(() => [{ label: "Settings", href: "/settings" }, { label: "Notifications" }]);
    let user = $derived(data.user);
    let canManageChannels = $derived(can(user?.permissions ?? [], "notifications.manage.channels"));
    let canManageRules = $derived(can(user?.permissions ?? [], "notifications.manage.rules"));

    const tabs = [
        { id: "channels", label: "Channels", icon: Radio },
        { id: "routing", label: "Routing", icon: MailCheck },
    ];
    // The tab lives in ?tab= so Routing can be linked to and survives a reload.
    let activeTab = $derived(
        page.url.searchParams.get("tab") === "routing" ? "routing" : "channels",
    );
    // The load's data for the tab the page opened on; a tab opened later
    // loads its own.
    let initial = $derived(data.initial);
    function setTab(id: string) {
        initial = { channels: null, routing: null };
        const url = new URL(page.url.href);
        if (id === "channels") url.searchParams.delete("tab");
        else url.searchParams.set("tab", id);
        void goto(url, { replace: true, reset: false });
    }
</script>

<RequireOrg {user}>
    <PageContainer>
        <PageHeader
            title="Notification delivery"
            subtitle="Where notifications go, and the rules that route events to them."
        />

        <Tabs {tabs} {activeTab} onChange={setTab} class="mt-4 mb-6" />

        {#if user?.activeOrgId}
            {#if activeTab === "channels"}
                <ChannelsTab
                    orgId={user.activeOrgId}
                    initial={initial.channels}
                    canManage={canManageChannels}
                    sendmailEnabled={user.instance.sendmailEnabled}
                />
            {:else}
                <RoutingTab
                    orgId={user.activeOrgId}
                    initial={initial.routing}
                    canManage={canManageRules}
                />
            {/if}
        {/if}
    </PageContainer>
</RequireOrg>
