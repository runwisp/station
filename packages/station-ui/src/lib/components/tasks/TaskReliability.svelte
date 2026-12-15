<script lang="ts">
    import { Card, DurationInput, Input, Select } from "@runwisp/ui";
    import Overridable from "./Overridable.svelte";
    import TaskFailures from "./TaskFailures.svelte";
    import OptionCards from "./OptionCards.svelte";
    import SectionHeading from "../SectionHeading.svelte";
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

    const restartPolicies = [
        { value: "never", label: "Never retry" },
        { value: "on-failure", label: "Retry on failure" },
        { value: "always", label: "Always rerun" },
    ] as const;
</script>

<section class="space-y-4">
    <SectionHeading>Reliability</SectionHeading>
    <Card padding="none">
        <div class="space-y-6 p-6">
            <Overridable field="restartPolicy">
                <OptionCards
                    label="Restart policy"
                    options={restartPolicies}
                    bind:value={restartPolicy}
                />
            </Overridable>

            <TaskFailures bind:failures {kind} purpose="Decides retries and alert severity." />

            {#if restartPolicy !== "never"}
                <div
                    class="border-outline-faint grid grid-cols-1 gap-4 border-t pt-4 sm:grid-cols-3"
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
                                    description: "Fixed delay between retries",
                                },
                                {
                                    value: "exponential",
                                    label: "Exponential",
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
