<!--
  Command-first connect modal. It leads with the deployment command, copyable
  immediately with a PASTE_TOKEN_HERE placeholder, so viewing "how do I connect"
  never mints a token. Generating a token is an explicit inline action that fills
  the placeholder in; the command is copyable with or without it.
-->

<script lang="ts">
    import Eyebrow from "../Eyebrow.svelte";
    import { RotateCw } from "@lucide/svelte";
    import { Alert, Button, Modal } from "@runwisp/ui";
    import DeployCommandTabs from "./DeployCommandTabs.svelte";
    import TokenField from "./TokenField.svelte";
    import { TOKEN_EXPIRY_DAYS } from "./presence.js";

    interface Props {
        open: boolean;
        onCreateToken: (expiresInDays: number) => Promise<string>;
        stationUrl?: string;
        onClose?: () => void;
    }

    let { open = $bindable(), onCreateToken, stationUrl, onClose }: Props = $props();

    let isGenerating = $state(false);
    let generatedToken = $state("");

    const heading = "Connect a daemon";

    // The command works before any token exists: the placeholder is a valid copy
    // target the user can paste their own token into. Plain letters, so pasting
    // it unchanged fails to authenticate instead of tripping a shell redirect.
    const PLACEHOLDER = "PASTE_TOKEN_HERE";
    const tokenValue = $derived(generatedToken || PLACEHOLDER);

    async function handleGenerate() {
        isGenerating = true;
        try {
            generatedToken = await onCreateToken(TOKEN_EXPIRY_DAYS);
        } catch {
            // The host reported it.
        } finally {
            isGenerating = false;
        }
    }

    function handleClose() {
        onClose?.();
        open = false;
        setTimeout(reset, 300);
    }

    function reset() {
        generatedToken = "";
    }
</script>

<Modal bind:open title={heading} size="lg" closable onClose={handleClose}>
    {#snippet footer()}
        <div class="flex w-full justify-end">
            <Button variant="primary" onclick={handleClose}>Done</Button>
        </div>
    {/snippet}

    <div class="space-y-5">
        <!-- Runner token: generate inline (optional: the command is copyable
             with the placeholder either way). -->
        <div>
            <Eyebrow class="mb-1.5">Runner token</Eyebrow>
            {#if generatedToken}
                <TokenField token={generatedToken} />
                <Alert variant="warning" class="mt-2"
                    >This token is only shown once. Copy it before closing.</Alert
                >
                <button
                    class="text-on-surface-muted hover:text-on-surface mt-2 inline-flex items-center gap-1.5 text-xs font-medium"
                    onclick={() => (generatedToken = "")}
                >
                    <RotateCw size={13} /> Generate a different token
                </button>
            {:else}
                <Button variant="secondary" loading={isGenerating} onclick={handleGenerate}>
                    Generate token
                </Button>
            {/if}
        </div>

        <DeployCommandTabs token={tokenValue} {stationUrl} />
    </div>
</Modal>
