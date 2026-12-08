<!--
  Command-first connect modal. It leads with the deployment command, copyable
  immediately with a PASTE_TOKEN_HERE placeholder, so viewing "how do I connect"
  never mints a token. Generating a token is an explicit inline action that fills
  the placeholder in; the command is copyable with or without it.
-->

<script lang="ts">
    import { Calendar, RotateCw, TriangleAlert as AlertTriangle } from "@lucide/svelte";
    import { Button, Modal, Select } from "@runwisp/ui";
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

    let expiration = $state("1y");
    let isGenerating = $state(false);
    let generatedToken = $state("");

    const heading = "Connect a daemon";
    const target = "machine";

    // The command works before any token exists: the placeholder is a valid copy
    // target the user can paste their own token into. Plain letters, so pasting
    // it unchanged fails to authenticate instead of tripping a shell redirect.
    const PLACEHOLDER = "PASTE_TOKEN_HERE";
    const tokenValue = $derived(generatedToken || PLACEHOLDER);

    async function handleGenerate() {
        isGenerating = true;
        try {
            generatedToken = await onCreateToken(TOKEN_EXPIRY_DAYS[expiration]);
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
        expiration = "1y";
    }
</script>

<Modal bind:open title={heading} size="lg" closable onClose={handleClose}>
    {#snippet footer()}
        <div class="flex w-full justify-end">
            <Button variant="primary" onclick={handleClose}>Done</Button>
        </div>
    {/snippet}

    <div class="space-y-5">
        <p class="text-on-surface-muted text-sm">
            Run the command below on your {target} to connect it. Paste your own access token, or generate
            one here.
        </p>

        <!-- Access token: generate inline (optional: the command is copyable
             with the placeholder either way). -->
        <div>
            <p
                class="text-on-surface-faint mb-1.5 font-mono text-[11px] font-medium tracking-[0.14em] uppercase"
            >
                Access token
            </p>
            {#if generatedToken}
                <TokenField token={generatedToken} />
                <div
                    class="text-warning-soft-text bevel-warning-soft-text mt-2 flex items-start gap-3 rounded-[3px] border border-transparent p-3 text-sm"
                >
                    <AlertTriangle size={16} class="text-warning mt-0.5 shrink-0" />
                    <p>This token is only shown once. Copy it before closing.</p>
                </div>
                <button
                    class="text-on-surface-muted hover:text-on-surface mt-2 inline-flex items-center gap-1.5 text-xs font-medium"
                    onclick={() => (generatedToken = "")}
                >
                    <RotateCw size={13} /> Generate a different token
                </button>
                <p class="text-on-surface-faint mt-1 text-xs">
                    This one stays valid until it expires. Revoke it under Manage access tokens if
                    you don't use it.
                </p>
            {:else}
                <div class="flex items-end gap-3">
                    <div class="w-44">
                        <Select
                            label="Token expiration"
                            bind:value={expiration}
                            options={[
                                { value: "30d", label: "30 days", icon: Calendar },
                                { value: "90d", label: "90 days", icon: Calendar },
                                { value: "1y", label: "1 year", icon: Calendar },
                                { value: "2y", label: "2 years", icon: Calendar },
                            ]}
                        />
                    </div>
                    <Button variant="primary" loading={isGenerating} onclick={handleGenerate}>
                        Generate token
                    </Button>
                </div>
            {/if}
        </div>

        <DeployCommandTabs token={tokenValue} {stationUrl} />

        {#if !generatedToken}
            <p class="text-on-surface-muted -mt-2 text-xs">
                Replace <code class="font-mono">{PLACEHOLDER}</code> with an access token: generate one
                above or reuse an existing one.
            </p>
        {/if}

        <!-- Connection hint -->
        <div class="text-on-surface-muted flex items-center gap-2 text-xs">
            <span class="bg-warning inline-block h-2 w-2 animate-pulse rounded-full"></span>
            Once the daemon connects, it shows up on this page.
        </div>
    </div>
</Modal>
