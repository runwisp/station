<script lang="ts">
    import Eyebrow from "../Eyebrow.svelte";
    import DeployCommandTabs from "./DeployCommandTabs.svelte";
    import TokenField from "./TokenField.svelte";

    interface Props {
        /** The runner token to embed in the deployment commands. */
        token: string;
        /** Station origin the daemon should dial. Falls back to the current origin. */
        stationUrl?: string;
    }

    let { token, stationUrl }: Props = $props();
</script>

<div class="space-y-5">
    <!-- Token field with copy -->
    <div>
        <Eyebrow class="mb-1.5">Runner token</Eyebrow>
        <TokenField {token} />
    </div>

    <DeployCommandTabs {token} {stationUrl} />
</div>
