<script lang="ts">
    import SectionHeading from "../SectionHeading.svelte";
    import { Card, Input, Toggle, Select } from "@runwisp/ui";
    import Overridable from "./Overridable.svelte";
    import TaskFailures from "./TaskFailures.svelte";
    import UnitInput from "./UnitInput.svelte";
    import { durationUnits } from "./runtime-units.js";
    import type { ServiceRestartBackoff, TaskKind } from "./types.js";

    // A service's runtime settings: how many instances, and how a crashed one
    // is brought back.
    let {
        instances = $bindable(),
        autostart = $bindable(),
        restartDelay = $bindable(),
        restartBackoff = $bindable(),
        backoffResetAfter = $bindable(),
        failures = $bindable(),
        kind,
    }: {
        instances?: number | null;
        autostart?: boolean;
        restartDelay?: number | null;
        restartBackoff?: ServiceRestartBackoff | null;
        backoffResetAfter?: number | null;
        failures?: string[] | null;
        kind?: TaskKind;
    } = $props();

    // Seed a sensible single instance the moment a task becomes a service.
    // Idempotent: once instances is >=1 (seeded here or loaded), it never rewrites.
    $effect(() => {
        if (instances == null || instances < 1) instances = 1;
    });
</script>

<!-- Instances: the desired live count. -->
<section class="space-y-4">
    <SectionHeading>Instances</SectionHeading>
    <Card padding="none">
        <div class="grid grid-cols-1 gap-6 p-6 sm:grid-cols-2">
            <Overridable field="instances">
                <Input
                    type="number"
                    label="Instances"
                    bind:value={instances}
                    placeholder="1"
                    min={1}
                    max={64}
                />
            </Overridable>
            <Overridable field="autostart">
                <div class="space-y-1.5">
                    <span class="text-on-surface-muted block font-mono text-xs font-medium"
                        >Autostart</span
                    >
                    <!-- h-9.5 matches the Input's height so the toggle sits level with it. -->
                    <div class="flex h-9.5 items-center">
                        <Toggle
                            label="Start automatically when applied"
                            checked={autostart}
                            onchange={(c) => (autostart = c)}
                        />
                    </div>
                </div>
            </Overridable>
        </div>
    </Card>
</section>

<!-- Restart backoff: how a crashed instance is brought back. -->
<section class="space-y-4">
    <SectionHeading>Restart backoff</SectionHeading>
    <Card padding="none">
        <div class="grid grid-cols-1 gap-6 p-6 sm:grid-cols-3">
            <Overridable field="restartDelay">
                <UnitInput
                    label="Restart delay"
                    bind:value={restartDelay}
                    units={durationUnits}
                    defaultUnit={1000}
                    placeholder="Default"
                />
            </Overridable>
            <Overridable field="restartBackoff">
                <Select
                    label="Backoff curve"
                    bind:value={restartBackoff}
                    placeholder="Constant"
                    options={[
                        {
                            value: "constant",
                            label: "Constant",
                            description: "Same delay between every restart.",
                        },
                        {
                            value: "linear",
                            label: "Linear",
                            description: "Delay grows by a fixed step.",
                        },
                        {
                            value: "exponential",
                            label: "Exponential",
                            description: "Delay doubles after each restart.",
                        },
                    ]}
                />
            </Overridable>
            <Overridable field="backoffResetAfter">
                <UnitInput
                    label="Backoff reset"
                    bind:value={backoffResetAfter}
                    units={durationUnits}
                    defaultUnit={1000}
                    placeholder="Default"
                />
            </Overridable>
        </div>
        <div class="border-outline-faint border-t p-6">
            <TaskFailures bind:failures {kind} />
        </div>
    </Card>
</section>
