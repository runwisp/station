<script lang="ts">
    import {
        CircleOff,
        MoveRight,
        RefreshCw,
        ShieldAlert,
        TrendingUp,
        TriangleAlert as AlertTriangle,
    } from "@lucide/svelte";
    import { Card, DurationInput, Input, Select } from "@runwisp/ui";
    import Overridable from "./Overridable.svelte";
    import TaskFailures from "./TaskFailures.svelte";
    import type { RestartPolicy, TaskKind } from "./types.js";

    // A task's automatic retry of failed runs.
    let {
        restartPolicy = $bindable(),
        maxRetries = $bindable(),
        retryDelay = $bindable(),
        retryBackoff = $bindable(),
        failures = $bindable(),
        kind,
    }: {
        restartPolicy: RestartPolicy;
        maxRetries: number | null;
        retryDelay: number | null;
        retryBackoff: "linear" | "exponential" | null;
        failures?: string[] | null;
        kind?: TaskKind;
    } = $props();

    // Task-only: a task run is retried as a new run, never "restarted"
    // (services restart, see the Restart Backoff section). Both retrying
    // policies stop after maxRetries, so the cap is part of the copy.
    const retryCap = $derived(
        maxRetries && maxRetries > 0
            ? `up to ${maxRetries} ${maxRetries === 1 ? "retry" : "retries"}`
            : "once max retries is set",
    );

    const restartPolicies = $derived([
        {
            value: "never",
            label: "Never retry",
            description: "A finished run is final.",
            icon: CircleOff,
            color: "text-on-surface-muted",
        },
        {
            value: "on-failure",
            label: "Retry on failure",
            description: `Run again when a run fails, ${retryCap}.`,
            icon: AlertTriangle,
            color: "text-warning",
        },
        {
            value: "always",
            label: "Always rerun",
            description: `Run again after every exit, ${retryCap}.`,
            icon: RefreshCw,
            color: "text-primary",
        },
    ] as const);
</script>

<section class="space-y-4">
    <h3
        class="text-on-surface-muted flex items-center gap-2 text-sm font-semibold tracking-wider uppercase"
    >
        <ShieldAlert size={16} /> Reliability
    </h3>
    <Card>
        <div class="space-y-6 p-6">
            <Overridable field="restartPolicy">
                <div class="grid grid-cols-1 gap-4 md:grid-cols-3">
                    {#each restartPolicies as policy (policy.value)}
                        {@const Icon = policy.icon}
                        {@const isActive = restartPolicy === policy.value}
                        <button
                            type="button"
                            class={[
                                "hover:border-primary relative flex flex-col gap-2 rounded-md border p-4 text-left transition-all",
                                isActive
                                    ? "border-primary bg-primary-soft ring-primary ring-1"
                                    : "border-outline bg-surface-raised",
                            ]}
                            onclick={() => (restartPolicy = policy.value)}
                        >
                            <div
                                class={[
                                    "flex h-8 w-8 items-center justify-center rounded-full transition-colors",
                                    isActive ? "bg-surface-raised" : "bg-surface-sunken",
                                    isActive ? policy.color : "text-on-surface-muted",
                                ]}
                            >
                                <Icon size={18} />
                            </div>
                            <div>
                                <div
                                    class={[
                                        "font-medium",
                                        isActive ? "text-primary-soft-text" : "text-on-surface",
                                    ]}
                                >
                                    {policy.label}
                                </div>
                                <div class="text-on-surface-muted mt-1 text-xs">
                                    {policy.description}
                                </div>
                            </div>
                        </button>
                    {/each}
                </div>
            </Overridable>

            <TaskFailures bind:failures {kind} purpose="Decides retries and alert severity." />

            {#if restartPolicy !== "never"}
                <div
                    class="animate-in fade-in slide-in-from-top-2 border-outline-faint grid grid-cols-1 gap-4 border-t pt-4 sm:grid-cols-3"
                >
                    <Overridable field="maxRetries">
                        <Input
                            type="number"
                            label="Max retries"
                            bind:value={maxRetries}
                            hint="Give up after N attempts"
                        />
                    </Overridable>
                    <Overridable field="retryDelay">
                        <DurationInput
                            label="Retry delay"
                            bind:value={retryDelay}
                            hint="Wait before retrying"
                        />
                    </Overridable>
                    <Overridable field="retryBackoff">
                        <Select
                            label="Backoff"
                            bind:value={retryBackoff}
                            options={[
                                {
                                    value: "linear",
                                    label: "Linear",
                                    icon: MoveRight,
                                    description: "Fixed delay between retries",
                                },
                                {
                                    value: "exponential",
                                    label: "Exponential",
                                    icon: TrendingUp,
                                    description: "Delay doubles after each attempt",
                                },
                            ]}
                            hint="Increase delay over time"
                        />
                    </Overridable>
                </div>
            {/if}
        </div>
    </Card>
</section>
