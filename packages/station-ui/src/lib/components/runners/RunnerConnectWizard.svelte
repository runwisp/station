<script lang="ts">
    import { Check, ArrowRight } from "@lucide/svelte";
    import { Alert, Button, Input, Link, LinkButton } from "@runwisp/ui";
    import { slide } from "svelte/transition";
    import { formatCalendarDate } from "@runwisp/ui/utils/format.js";
    import RunnerDeployInstructions from "./RunnerDeployInstructions.svelte";
    import { alreadyReported } from "@runwisp/station-common";

    export interface RunnerCreationData {
        id: string;
        concurrencyLimit: number | null;
    }

    export interface ConnectionInfo {
        token: string;
        /** When the token stops working. */
        expiresAt?: string;
    }

    interface Props {
        onSubmit: (data: RunnerCreationData) => Promise<ConnectionInfo>;
        onCancel?: () => void;
        onFinish?: () => void;
        /** "Connect another": forget the previous runner's connection state. */
        onReset?: () => void;
        /** Flips true once the new runner's daemon dials in (the host polls). */
        connected?: boolean;
        /** Whether the connected runner runs Station tasks; null until known. */
        stationDispatch?: boolean | null;
        /** runwisp.toml tasks the connected runner synced. */
        tomlTaskCount?: number;
        /** The station's public origin for the connect command, when known. */
        stationUrl?: string;
    }

    let {
        onSubmit,
        onCancel,
        onFinish,
        onReset,
        connected = false,
        stationDispatch = null,
        tomlTaskCount = 0,
        stationUrl,
    }: Props = $props();

    // After this long without a connection, say what usually goes wrong.
    const STUCK_AFTER_MS = 30_000;
    let stuck = $state(false);
    $effect(() => {
        if (step !== 2 || connected) {
            stuck = false;
            return;
        }
        const id = setTimeout(() => (stuck = true), STUCK_AFTER_MS);
        return () => clearTimeout(id);
    });

    // Connected, but the daemon only runs its own runwisp.toml tasks.
    const tomlOnly = $derived(connected && stationDispatch === false);

    const stepLabels = ["Name", "Install"];

    let step = $state(1);
    // A new runner starts unlimited; its page sets a limit when one is needed.
    let formData = $state<RunnerCreationData>({
        id: "",
        concurrencyLimit: null,
    });
    let result = $state<ConnectionInfo | null>(null);
    let isSubmitting = $state(false);
    let error = $state<string | null>(null);
    // The ID taken by a runner that already exists (a 409): its page mints a
    // new token, say after leaving this wizard before copying one.
    let existingId = $state<string | null>(null);

    // The ID must be letters, digits and dashes (the API rejects anything
    // else), so shape it as the user types instead of failing on submit:
    // "Web Prod 1" becomes "web-prod-1".
    function slugify(v: string): string {
        return v
            .toLowerCase()
            .replace(/[^a-z0-9-]+/g, "-")
            .replace(/-{2,}/g, "-")
            .replace(/^-/, "")
            .slice(0, 32);
    }

    function connectAnother() {
        step = 1;
        formData = { id: "", concurrencyLimit: null };
        result = null;
        onReset?.();
    }

    async function handleSubmit(e?: SubmitEvent) {
        e?.preventDefault();
        formData.id = formData.id.replace(/-+$/, "");
        if (!formData.id) return;
        isSubmitting = true;
        error = null;
        existingId = null;
        try {
            result = await onSubmit(formData);
            step = 2;
        } catch (e) {
            // The API client may have toasted it already; then say nothing twice.
            if (!alreadyReported(e))
                error = e instanceof Error ? e.message : "Failed to create runner";
            if ((e as { status?: number }).status === 409) existingId = formData.id;
        } finally {
            isSubmitting = false;
        }
    }
</script>

<div class="bg-surface-raised shadow-card rounded-[3px]">
    <!-- Header / Stepper -->
    <div class="border-outline-faint border-b p-6">
        <!-- Stepper -->
        <div class="flex items-center justify-center">
            {#each [1, 2] as s (s)}
                <div class="flex items-center gap-2">
                    <div
                        class="flex h-8 w-8 items-center justify-center rounded-full border-2 text-sm font-semibold
                        {step === s
                            ? 'bevel-primary text-primary border-transparent'
                            : step > s
                              ? 'border-primary bg-primary text-on-primary'
                              : 'border-outline text-on-surface-faint'}"
                    >
                        {#if step > s}<Check size={16} />{:else}{s}{/if}
                    </div>
                    <span
                        class="text-xs font-medium {step >= s
                            ? 'text-on-surface'
                            : 'text-on-surface-faint'}">{stepLabels[s - 1]}</span
                    >
                    {#if s < 2}
                        <div
                            class="bg-surface-sunken mx-2 h-0.5 w-12 {step > s ? 'bg-primary' : ''}"
                        ></div>
                    {/if}
                </div>
            {/each}
        </div>
    </div>

    <div class="p-6">
        {#if step === 1}
            <!-- A form, so Enter in the ID field creates the runner. -->
            <form class="mx-auto max-w-lg space-y-6" onsubmit={handleSubmit}>
                <h2 class="text-on-surface text-center text-lg font-semibold">Name your runner</h2>

                <div class="space-y-4">
                    <Input
                        label="Runner ID"
                        placeholder="e.g. prod-1"
                        bind:value={formData.id}
                        oninput={() => (formData.id = slugify(formData.id))}
                        maxlength={32}
                        autofocus
                    />
                </div>

                {#if error}
                    <div
                        class="bevel-danger-soft-text text-danger-soft-text rounded-[3px] p-3 text-sm"
                        transition:slide
                    >
                        {error}
                        {#if existingId}
                            <a class="underline" href="/runners/{existingId}">Open {existingId}</a> to
                            generate a new token for it.
                        {/if}
                    </div>
                {/if}

                <div class="flex items-center justify-between pt-4">
                    <Button type="button" variant="ghost" onclick={onCancel}>Cancel</Button>
                    <Button
                        type="submit"
                        variant="primary"
                        loading={isSubmitting}
                        disabled={!formData.id}
                    >
                        Create runner <ArrowRight size={16} class="ml-2" />
                    </Button>
                </div>
            </form>
        {:else if step === 2 && result}
            <div class="mx-auto max-w-2xl text-center">
                <div
                    class="bevel-success-soft-text text-success-soft-text mx-auto mb-4 flex h-14 w-14 items-center justify-center rounded-full"
                >
                    <Check size={28} strokeWidth={3} />
                </div>
                <h2 class="text-on-surface text-xl font-bold">Runner created</h2>

                <div class="mt-6 space-y-5 text-left">
                    <Alert variant="warning">
                        Copy the token now. It is shown only once; if you lose it, generate a new
                        one from the runner's page.
                        {#if result.expiresAt}
                            It expires on {formatCalendarDate(result.expiresAt)}; generate a new one
                            before then.
                        {/if}
                    </Alert>
                    <RunnerDeployInstructions token={result.token} {stationUrl} />
                </div>

                {#if tomlOnly}
                    <div class="mt-4 text-left" role="status">
                        <Alert
                            variant="warning"
                            title="Connected, but this runner only runs its runwisp.toml tasks"
                        >
                            <div class="space-y-2">
                                <p>
                                    To also run tasks you create in Station, restart its daemon with
                                    <code class="font-mono">RUNWISP_ALLOW=station-defaults</code>.
                                </p>
                            </div>
                        </Alert>
                    </div>
                {:else}
                    <div
                        class="mt-4 flex items-center justify-center gap-2 text-sm {connected
                            ? 'text-success-soft-text font-medium'
                            : 'text-on-surface-muted'}"
                        role="status"
                    >
                        {#if connected}
                            <Check size={16} /> Connected. Your runner is online.
                        {:else}
                            <span class="bg-warning inline-block h-2 w-2 animate-pulse rounded-full"
                            ></span>
                            Waiting for the daemon to connect…
                        {/if}
                    </div>
                    {#if stuck}
                        <div class="mt-4 text-left" role="status">
                            <Alert variant="info" title="Still waiting? Check the runner's log">
                                <code class="font-mono">docker logs runwisp</code> says what went
                                wrong.
                                <Link href="/docs/troubleshooting#a-daemon-doesnt-connect"
                                    >Troubleshooting</Link
                                >
                            </Alert>
                        </div>
                    {/if}
                {/if}

                <div class="mt-8 flex justify-center gap-3">
                    <Button variant="secondary" onclick={connectAnother}>Connect another</Button>
                    {#if connected && tomlTaskCount > 0}
                        <LinkButton variant="secondary" href="/tasks/new?runner={formData.id}"
                            >{tomlOnly ? "Create a task anyway" : "Create a task"}</LinkButton
                        >
                        <Button variant="primary" onclick={onFinish}>View its tasks</Button>
                    {:else if connected}
                        <Button variant="secondary" onclick={onFinish}>View runner</Button>
                        <LinkButton variant="primary" href="/tasks/new?runner={formData.id}"
                            >{tomlOnly
                                ? "Create a task anyway"
                                : "Create your first task"}</LinkButton
                        >
                    {:else}
                        <Button variant="primary" onclick={onFinish}>Done</Button>
                    {/if}
                </div>
            </div>
        {/if}
    </div>
</div>
