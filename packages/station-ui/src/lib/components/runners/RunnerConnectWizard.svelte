<script lang="ts">
    import { Check, ArrowRight } from "@lucide/svelte";
    import { AccordionItem, Alert, Button, Input, LinkButton } from "@runwisp/ui";
    import { fade, slide } from "svelte/transition";
    import { formatCalendarDate } from "@runwisp/ui/utils/format.js";
    import RunnerDeployInstructions from "./RunnerDeployInstructions.svelte";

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
    let formData = $state<RunnerCreationData>({
        id: "",
        concurrencyLimit: null,
    });
    let result = $state<ConnectionInfo | null>(null);
    let isSubmitting = $state(false);
    let error = $state<string | null>(null);
    let advancedOpen = $state(false);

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
        try {
            result = await onSubmit(formData);
            step = 2;
        } catch (e) {
            error = e instanceof Error ? e.message : "Failed to create runner";
        } finally {
            isSubmitting = false;
        }
    }
</script>

<div class="border-outline bg-surface-raised rounded-md border shadow-sm">
    <!-- Header / Stepper -->
    <div class="border-outline-faint border-b p-6">
        <!-- Stepper -->
        <div class="flex items-center justify-center">
            {#each [1, 2] as s (s)}
                <div class="flex items-center gap-2">
                    <div
                        class="flex h-8 w-8 items-center justify-center rounded-full border-2 text-sm font-semibold transition-colors
                        {step === s
                            ? 'border-primary bg-primary-soft text-primary'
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
                            class="bg-surface-sunken mx-2 h-0.5 w-12 transition-colors {step > s
                                ? 'bg-primary'
                                : ''}"
                        ></div>
                    {/if}
                </div>
            {/each}
        </div>
    </div>

    <div class="p-6">
        {#if step === 1}
            <!-- A form, so Enter in the ID field creates the runner. -->
            <form
                in:fade={{ duration: 200 }}
                class="mx-auto max-w-lg space-y-6"
                onsubmit={handleSubmit}
            >
                <div class="text-center">
                    <h2 class="text-on-surface text-lg font-semibold">Name your runner</h2>
                    <p class="text-on-surface-muted text-sm">
                        A runner is the RunWisp daemon on one machine, or on several that share its
                        token and its tasks.
                    </p>
                </div>

                <div class="space-y-4">
                    <Input
                        label="Runner ID"
                        placeholder="e.g. prod-1"
                        bind:value={formData.id}
                        oninput={() => (formData.id = slugify(formData.id))}
                        maxlength={32}
                        hint="Up to 32 characters: letters, digits and dashes."
                        autofocus
                    />

                    <!-- The defaults suit a first runner; tucked away so this step is just the ID. -->
                    <AccordionItem variant="framed" bind:open={advancedOpen}>
                        {#snippet title()}
                            <span class="text-on-surface text-sm font-medium"
                                >Max parallel runs</span
                            >
                            <span class="text-on-surface-faint ml-2 text-xs"
                                >Advanced · defaults are fine</span
                            >
                        {/snippet}
                        <div class="grid grid-cols-2 gap-4">
                            <div>
                                <Input
                                    label="Max parallel runs"
                                    type="number"
                                    min={1}
                                    placeholder="Unlimited"
                                    bind:value={formData.concurrencyLimit}
                                    hint="Across all of this runner's daemons. Leave empty for no limit."
                                />
                            </div>
                        </div>
                    </AccordionItem>
                </div>

