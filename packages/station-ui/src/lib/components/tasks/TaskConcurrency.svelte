<!-- Concurrency section of the Runtime tab: how many runs at once and what
     happens at the limit. -->
<script lang="ts">
    import type { ConcurrencyBehavior } from "./types.js";
    import Overridable from "./Overridable.svelte";
    import OptionCards from "./OptionCards.svelte";
    import SectionHeading from "../SectionHeading.svelte";
    import { Card, Input, DurationInput } from "@runwisp/ui";

    let {
        concurrencyLimit = $bindable(),
        timeout = $bindable(),
        concurrencyBehavior = $bindable(),
        maxQueueSize = $bindable(),
    } = $props<{
        concurrencyLimit: number | null;
        timeout: number | null;
        concurrencyBehavior: ConcurrencyBehavior;
        maxQueueSize: number | null;
    }>();

    const behaviors = [
        { value: "queue", label: "Queue" },
        { value: "skip", label: "Skip" },
        { value: "terminate", label: "Terminate" },
    ] as const;
</script>

<section class="space-y-4">
    <SectionHeading>Concurrency &amp; Limits</SectionHeading>
    <Card padding="none">
        <div class="space-y-8 p-6">
            <div class="grid grid-cols-1 gap-6 sm:grid-cols-2">
                <Overridable field="concurrencyLimit">
                    <Input
                        type="number"
                        label="Max concurrent runs"
                        bind:value={concurrencyLimit}
                        placeholder="Unlimited"
                    />
                </Overridable>
                <Overridable field="timeout">
                    <DurationInput label="Timeout" bind:value={timeout} placeholder="None" />
                </Overridable>
            </div>

            <Overridable field="concurrencyBehavior">
                <OptionCards
                    label="When the limit is reached"
                    showLabel
                    options={behaviors}
                    bind:value={concurrencyBehavior}
                />
            </Overridable>

            <Overridable field="maxQueueSize">
                <Input
                    type="number"
                    label="Max queue size"
                    bind:value={maxQueueSize}
                    placeholder="1"
                    min={0}
                />
            </Overridable>
        </div>
    </Card>
</section>
