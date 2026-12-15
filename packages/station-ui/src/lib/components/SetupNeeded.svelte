<!-- Shown on sign-in and sign-up while the station has no account yet: the
     first account can only be created through the setup link the station
     logs at boot, so a form here would just fail. The link names the address
     the station listens on (localhost in a container), so it also takes the
     pasted link or its code and carries on at this page's own address. -->
<script lang="ts">
    import { Button, Input } from "@runwisp/ui";
    import AuthCard from "./AuthCard.svelte";
    import { setupCode } from "./setup-code.js";

    interface Props {
        /** Called with the setup code taken from what was pasted. */
        onSetupCode?: (code: string) => void | Promise<void>;
    }

    let { onSetupCode }: Props = $props();

    const docsUrl = "/docs/administration#first-account";
    let pasted = $state("");

    function submit(e: SubmitEvent) {
        e.preventDefault();
        const code = setupCode(pasted);
        if (code) onSetupCode?.(code);
    }
</script>

<AuthCard>
    {#snippet header()}
        <div class="space-y-2">
            <h2 class="text-on-surface text-xl font-semibold">Finish setting up this station</h2>
            <p class="text-on-surface-muted text-sm">
                The owner account needs the setup link from the station's log.
            </p>
        </div>
    {/snippet}

    <code class="text-on-surface block text-center font-mono text-xs"
        >docker compose logs station | grep setup=</code
    >

    {#if onSetupCode}
        <form class="space-y-4" onsubmit={submit}>
            <Input
                label="Setup link or code"
                placeholder="http://localhost:8787/signup?setup=..."
                bind:value={pasted}
                required
            />
            <Button variant="primary" fullWidth type="submit">Continue</Button>
        </form>
    {/if}

    <p class="text-on-surface-muted text-center text-xs">
        <a class="text-primary hover:underline" href={docsUrl} target="_blank" rel="noreferrer"
            >Self-hosting guide: First boot</a
        >
    </p>
</AuthCard>
