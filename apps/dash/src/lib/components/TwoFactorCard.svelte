<!--
  The profile page's two-factor sign-in: turning it on (password, then the QR
  code and a first code, then the recovery codes), new recovery codes and
  turning it off, each confirmed with the password.
-->
<script lang="ts">
    import { Button, Card, CodeBlock, Input, Modal, Toggle } from "@runwisp/ui";
    import { refreshAll } from "$app/navigation";
    import { apiClient } from "#lib/api/client.js";
    import { ApiError, errorMessage, toastError, unwrap, unwrapVoid } from "#lib/api/errors.js";
    import type { components } from "#lib/api/schema.js";
    import QrCode from "./QrCode.svelte";

    let {
        status,
        username,
    }: { status: components["schemas"]["TwoFactorOutputBody"]; username: string } = $props();

    const ACTIONS = {
        enable: { title: "Turn on two-factor", button: "Continue", variant: "primary" },
        codes: {
            title: "Replace recovery codes?",
            button: "Replace",
            variant: "primary",
        },
        disable: { title: "Turn off two-factor?", button: "Turn off", variant: "danger" },
    } as const;

    let open = $state(false);
    let action = $state<keyof typeof ACTIONS>("enable");
    let step = $state<"password" | "scan" | "codes">("password");
    let busy = $state(false);
    let password = $state("");
    let code = $state("");
    let error = $state<string>();
    let setup = $state<components["schemas"]["TwoFactorSetupOutputBody"] | null>(null);
    let recoveryCodes = $state<string[]>([]);

    function start(next: typeof action) {
        action = next;
        step = "password";
        password = "";
        code = "";
        error = undefined;
        setup = null;
        recoveryCodes = [];
        open = true;
    }

    async function confirmPassword() {
        const body = { password };
        if (action === "enable") {
            setup = unwrap(await apiClient.POST("/api/v1/me/two-factor/setup", { body }));
            step = "scan";
        } else if (action === "codes") {
            const out = unwrap(
                await apiClient.POST("/api/v1/me/two-factor/recovery-codes", { body }),
            );
            showCodes(out.recoveryCodes);
        } else {
            unwrapVoid(await apiClient.POST("/api/v1/me/two-factor/disable", { body }));
            open = false;
        }
        password = "";
    }

    async function confirmCode() {
        if (!setup) return;
        const body = { setupToken: setup.setupToken, code };
        showCodes(unwrap(await apiClient.POST("/api/v1/me/two-factor", { body })).recoveryCodes);
    }

    function showCodes(codes: string[]) {
        recoveryCodes = codes;
        setup = null;
        step = "codes";
    }

    async function submit(event: SubmitEvent) {
        event.preventDefault();
        if (busy) return;
        busy = true;
        try {
            await (step === "password" ? confirmPassword() : confirmCode());
        } catch (err) {
            // On the field: a toast would sit behind the open dialog.
            if (err instanceof ApiError && err.status !== 409) {
                error = errorMessage(err);
                return;
            }
            toastError(err, "Couldn't change two-factor sign-in.");
            // 409: turned on or off in another tab meanwhile. Show how it is now.
            open = false;
        } finally {
            busy = false;
        }
        if (step !== "scan") await refreshAll();
    }
</script>

<Card padding="lg">
    <div class="flex items-center justify-between gap-4">
        <h2 class="text-sm font-semibold text-on-surface">Two-factor sign-in</h2>
        <!-- Shows the saved state: a flip only opens the dialog, so cancelling
             leaves it where it was. -->
        <Toggle
            bind:checked={() => status.enabled, () => start(status.enabled ? "disable" : "enable")}
            label="Two-factor sign-in"
            class="shrink-0 [&>div]:sr-only"
        />
    </div>
    {#if status.enabled}
        <div class="mt-4 flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
            <p class="text-sm text-on-surface-muted">
                {status.recoveryCodesLeft}
                {status.recoveryCodesLeft === 1 ? "recovery code" : "recovery codes"} left
            </p>
            <Button variant="secondary" size="sm" onclick={() => start("codes")}>Replace</Button>
        </div>
    {/if}
</Card>

<!-- The recovery codes are shown once, so only Done closes them. -->
<Modal
    bind:open
    title={step === "codes"
        ? "Save your recovery codes"
        : step === "scan"
          ? "Scan the QR code"
          : ACTIONS[action].title}
    size="md"
    closable={!busy && step !== "codes"}
>
    <!-- pb-1: room for the last field's focus ring, which the dialog would clip. -->
    <form id="two-factor-form" class="space-y-4 pb-1 text-on-surface-muted" onsubmit={submit}>
        {#if step === "password"}
            {#if action === "codes"}
                <p>Your current recovery codes stop working.</p>
            {:else if action === "disable"}
                <p>Your password alone will sign you in.</p>
            {/if}
            <!-- Tells password managers whose password this is. -->
            <input
                type="text"
                name="username"
                autocomplete="username"
                value={username}
                readonly
                hidden
            />
            <Input
                label="Password"
                type="password"
                bind:value={password}
                bind:error
                required
                autofocus
                autocomplete="current-password"
            />
        {:else if step === "scan" && setup}
            <!-- A link, for setting up on the phone that has the app. -->
            <a href={setup.uri} class="mx-auto block w-fit" aria-label="Open in authenticator app">
                <QrCode text={setup.uri} />
            </a>
            <!-- The gaps are letter-spacing on each group's last character, so
                 the secret selects and copies as one unbroken word. 25ch fits
                 two pairs of groups a line, with room to spare; a narrower
                 screen fits one. -->
            <CodeBlock
                code={setup.secret}
                variant="surface"
                size="sm"
                class="[&_code]:block [&_code]:max-w-[25ch] [&_pre]:whitespace-normal"
            >
                {#each setup.secret as char, i (i)}{#if i && i % 8 === 0}<wbr />{/if}<span
                        class:tracking-[1ch]={i % 4 === 3}>{char}</span
                    >{/each}
            </CodeBlock>
            <Input
                label="Code from your authenticator app"
                bind:value={code}
                bind:error
                required
                autofocus
                inputmode="numeric"
                autocomplete="one-time-code"
                maxlength={64}
            />
        {:else}
            <p>Each works once, for signing in without your phone.</p>
            <CodeBlock code={recoveryCodes.join("\n")} variant="surface" size="sm" />
        {/if}
    </form>
    {#snippet footer()}
        <div class="flex justify-end gap-3">
            {#if step === "codes"}
                <Button variant="primary" onclick={() => (open = false)}>Done</Button>
            {:else}
                <Button variant="secondary" disabled={busy} onclick={() => (open = false)}>
                    Cancel
                </Button>
                <Button
                    type="submit"
                    form="two-factor-form"
                    variant={ACTIONS[action].variant}
                    loading={busy}
                    disabled={step === "password" ? !password : !code.trim()}
                >
                    {step === "scan" ? "Turn on" : ACTIONS[action].button}
                </Button>
            {/if}
        </div>
    {/snippet}
</Modal>
