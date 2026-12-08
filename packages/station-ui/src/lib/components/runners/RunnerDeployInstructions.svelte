<script lang="ts">
    import DeployCommandTabs from "./DeployCommandTabs.svelte";
    import TokenField from "./TokenField.svelte";

    interface Props {
        /** The runner access token to embed in the deployment commands. */
        token: string;
        /** Station origin the daemon should dial. Falls back to the current origin. */
        stationUrl?: string;
    }

    let { token, stationUrl }: Props = $props();
</script>

<div class="space-y-5">
    <!-- Token field with copy -->
    <div>
        <p
            class="text-on-surface-faint mb-1.5 font-mono text-[11px] font-medium tracking-[0.14em] uppercase"
        >
            Access token
        </p>
        <TokenField {token} />
    </div>

    <DeployCommandTabs {token} {stationUrl} />
</div>
