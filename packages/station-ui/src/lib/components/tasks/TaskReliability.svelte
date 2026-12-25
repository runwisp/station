<script lang="ts">
    import { Card, Input, Select } from "@runwisp/ui";
    import Overridable from "./Overridable.svelte";
    import TaskFailures from "./TaskFailures.svelte";
    import OptionCards from "./OptionCards.svelte";
    import DurationField from "../DurationField.svelte";
    import SectionHeading from "../SectionHeading.svelte";
    import type { TaskEditFields } from "./task-detail-state.js";
    import { countError } from "./form-problem.js";

    // A task's automatic retry of failed runs.
    let { form = $bindable() }: { form: TaskEditFields } = $props();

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
                    bind:value={form.restartPolicy}
                />
            </Overridable>

            <TaskFailures bind:form />

            {#if form.restartPolicy !== "never"}
                <div
                    class="border-outline-faint grid grid-cols-1 gap-4 border-t pt-4 sm:grid-cols-3"
                >
                    <Overridable field="maxRetries">
                        <Input
                            type="number"
                            min={0}
                            label="Max retries"
                            bind:value={form.maxRetries}
                            bind:error={() => countError("maxRetries", form.maxRetries), () => {}}
                        />
                    </Overridable>
                    <Overridable field="retryDelay">
                        <DurationField label="Retry delay" bind:value={form.retryDelay} />
                    </Overridable>
                    <Overridable field="retryBackoff">
                        <Select
                            label="Backoff"
                            bind:value={form.retryBackoff}
                            options={[
                                {
                                    value: "linear",
                                    label: "Linear",
                                    description: "Delay grows by a fixed step",
                                },
                                {
                                    value: "exponential",
                                    label: "Exponential",
                                    description: "Delay doubles after each attempt",
                                },
                            ]}
                        />
                    </Overridable>
                </div>
            {/if}
        </div>
    </Card>
</section>
