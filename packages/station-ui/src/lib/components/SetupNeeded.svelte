<!-- Shown on sign-in and sign-up while the station has no account yet: the
     first account can only be created through the setup link the station
     logs at boot, so a form here would just fail. -->
<script lang="ts">
    import { fade } from "svelte/transition";
    import { KeyRound } from "@lucide/svelte";

    import { Card, Logo } from "@runwisp/ui";
    import Wordmark from "./Wordmark.svelte";

    const docsUrl = "/docs/administration#first-account";
</script>

<div class="bg-surface flex min-h-screen items-center justify-center p-6">
    <div class="w-full max-w-md" in:fade={{ duration: 300, delay: 150 }}>
        <Card padding="lg" shadow="md">
            <div class="space-y-6">
                <div class="flex flex-col items-center space-y-4 text-center">
                    <div class="flex items-center gap-2">
                        <Logo size="xl" />
                        <h1><Wordmark class="text-2xl" /></h1>
                    </div>
                    <div class="bevel-primary rounded-full p-4">
                        <KeyRound size={40} class="text-primary" />
                    </div>
                    <div class="space-y-2">
                        <h2 class="text-on-surface text-xl font-semibold">
                            Finish setting up this station
                        </h2>
                        <p class="text-on-surface-muted text-sm">
                            There's no account yet. The first account, the owner, is created through
                            a one-time setup link the station prints to its log when it starts.
                        </p>
                    </div>
                </div>

                <div class="bg-surface-sunken space-y-2 rounded-[3px] p-4 text-sm">
                    <p class="text-on-surface-muted">Find it with:</p>
                    <code class="text-on-surface block font-mono text-xs"
                        >docker compose logs station | grep setup=</code
                    >
                </div>

                <p class="text-on-surface-muted text-center text-xs">
                    <a
                        class="text-primary hover:underline"
                        href={docsUrl}
                        target="_blank"
                        rel="noreferrer">Self-hosting guide: First boot</a
                    >
                </p>
            </div>
        </Card>
    </div>
</div>
