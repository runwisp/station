<script lang="ts">
    import { Button, PageContainer } from "@runwisp/ui";
    import { PageTabs, PageTitle } from "@runwisp/station-ui";
    import { page } from "$app/state";
    import { goto } from "$app/navigation";
    import { MailCheck, Plus, Radio } from "@lucide/svelte";
    import { can } from "#lib/auth/permissions.js";
    import RequireOrg from "#lib/components/RequireOrg.svelte";
    import ChannelsTab from "./ChannelsTab.svelte";
    import RoutingTab from "./RoutingTab.svelte";
    import type { PageData } from "./$types";

    let { data }: { data: PageData } = $props();
    let user = $derived(data.user);
    let canManageChannels = $derived(can(user?.permissions ?? [], "notifications.manage.channels"));
    let canManageRules = $derived(can(user?.permissions ?? [], "notifications.manage.rules"));

    // Rules first: they say what you'll hear about; channels are set up once.
    const tabs = [
        { id: "routing", label: "Rules", icon: MailCheck },
        { id: "channels", label: "Channels", icon: Radio },
    ];
    // The tab lives in ?tab= so Channels can be linked to and survives a reload.
    let activeTab = $derived(
        page.url.searchParams.get("tab") === "channels" ? "channels" : "routing",
    );
    // The load's data for the tab the page opened on; a tab opened later
    // loads its own.
    let initial = $derived(data.initial);
    function setTab(id: string) {
        initial = { channels: null, routing: null };
        const url = new URL(page.url.href);
        if (id === "routing") url.searchParams.delete("tab");
        else url.searchParams.set("tab", id);
        void goto(url, { replace: true, reset: false });
    }

    let channelsTab = $state<ChannelsTab>();
    let routingTab = $state<RoutingTab>();
    let shown = $derived(
        activeTab === "channels"
            ? { tab: channelsTab, canManage: canManageChannels, label: "Add channel" }
            : { tab: routingTab, canManage: canManageRules, label: "Add rule" },
    );
</script>

<RequireOrg {user}>
    <PageContainer>
        <PageTitle title="Notifications" parents={[{ label: "Settings", href: "/settings" }]} />

        <PageTabs {tabs} {activeTab} onChange={setTab} class="mb-5">
            {#snippet actions()}
                {#if shown.canManage && shown.tab && !shown.tab.isEmpty()}
                    <Button variant="primary" size="sm" onclick={() => shown.tab?.add()}>
                        {#snippet icon()}<Plus size={16} />{/snippet}
                        {shown.label}
                    </Button>
                {/if}
            {/snippet}
        </PageTabs>

        {#if user?.activeOrgId}
            {#if activeTab === "channels"}
                <ChannelsTab
                    bind:this={channelsTab}
                    orgId={user.activeOrgId}
                    initial={initial.channels}
                    canManage={canManageChannels}
                    sendmailEnabled={user.instance.sendmailEnabled}
                />
            {:else}
                <RoutingTab
                    bind:this={routingTab}
                    orgId={user.activeOrgId}
                    initial={initial.routing}
                    canManage={canManageRules}
                />
            {/if}
        {/if}
    </PageContainer>
</RequireOrg>
