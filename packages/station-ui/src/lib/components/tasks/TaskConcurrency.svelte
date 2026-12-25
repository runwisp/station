<!-- Concurrency section of the Runtime tab: how many runs at once and what
     happens at the limit. -->
<script lang="ts">
    import type { TaskEditFields } from "./task-detail-state.js";
    import { countError } from "./form-problem.js";
    import Overridable from "./Overridable.svelte";
    import OptionCards from "./OptionCards.svelte";
    import DurationField from "../DurationField.svelte";
    import SectionHeading from "../SectionHeading.svelte";
    import { Card, Input } from "@runwisp/ui";

    let { form = $bindable() }: { form: TaskEditFields } = $props();

    const behaviors = [
        { value: "queue", label: "Queue" },
        { value: "skip", label: "Skip" },
        { value: "terminate", label: "Terminate" },
    ] as const;
</script>

<section class="space-y-4">
    <SectionHeading>Concurrency and limits</SectionHeading>
    <Card padding="none">
        <div class="space-y-8 p-6">
            <div class="grid grid-cols-1 gap-6 sm:grid-cols-2">
                <Overridable field="concurrencyLimit">
                    <Input
                        type="number"
                        label="Max concurrent runs"
                        min={0}
                        bind:value={form.concurrencyLimit}
                        bind:error={
                            () => countError("concurrencyLimit", form.concurrencyLimit), () => {}
                        }
                        placeholder="Unlimited"
                    />
                </Overridable>
                <Overridable field="maxQueueSize">
                    <Input
                        type="number"
                        label="Max queue size"
                        bind:value={form.maxQueueSize}
                        bind:error={() => countError("maxQueueSize", form.maxQueueSize), () => {}}
                        placeholder="1"
                        min={0}
                    />
                </Overridable>
            </div>

            <Overridable field="concurrencyBehavior">
                <OptionCards
                    label="When the limit is reached"
                    showLabel
                    options={behaviors}
                    bind:value={form.concurrencyBehavior}
                />
            </Overridable>

            <div class="grid grid-cols-1 gap-6 sm:grid-cols-2">
                <Overridable field="timeout">
                    <DurationField
                        label="Timeout"
                        bind:value={form.timeout}
                        defaultUnit="minutes"
                        placeholder="None"
                    />
                </Overridable>
                <Overridable field="warnAfter">
                    <DurationField
                        label="Warn after"
                        bind:value={form.warnAfter}
                        defaultUnit="minutes"
                        placeholder="Never"
                    />
                </Overridable>
            </div>
        </div>
    </Card>
</section>
