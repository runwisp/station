<script lang="ts">
    import EntityDetailHeader from "../EntityDetailHeader.svelte";
    import { Server } from "@lucide/svelte";
    import RunnerConnectWizard, {
        type ConnectionInfo,
        type RunnerCreationData,
    } from "./RunnerConnectWizard.svelte";
    import { PageContainer } from "@runwisp/ui";

    let {
        onSubmit,
        onFinish,
        onCancel,
        onReset,
        connected = false,
        stationDispatch = null,
        tomlTaskCount = 0,
        stationUrl,
    } = $props<{
        onSubmit: (data: RunnerCreationData) => Promise<ConnectionInfo>;
        onFinish: () => void;
        onCancel: () => void;
        onReset?: () => void;
        connected?: boolean;
        stationDispatch?: boolean | null;
        tomlTaskCount?: number;
        stationUrl?: string;
    }>();
</script>

<PageContainer class="space-y-8">
    <EntityDetailHeader
        title="Connect a new runner"
        id=""
        breadcrumbItems={[{ label: "Runners", href: "/runners" }, { label: "Connect runner" }]}
        icon={Server}
        meta={[
            {
                type: "text",
                label: "Run the RunWisp daemon on a machine and connect it to this station.",
            },
        ]}
    />

    <RunnerConnectWizard
        {onSubmit}
        {onFinish}
        {onCancel}
        {onReset}
        {connected}
        {stationDispatch}
        {tomlTaskCount}
        {stationUrl}
    />
</PageContainer>
