<script lang="ts">
    import { Boxes, MoveRight, RefreshCw, TrendingUp } from "@lucide/svelte";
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
    <h3
        data-rw-heading
        class="text-on-surface-muted flex items-center gap-2 font-mono text-xs font-medium tracking-[0.14em] uppercase"
    >
        <Boxes size={16} /> Instances
    </h3>
    <Card padding="none">
        <div class="grid grid-cols-1 gap-6 p-6 sm:grid-cols-2">
            <Overridable field="instances">
                <Input
                    type="number"
                    label="Instances"
                    bind:value={instances}
                    placeholder="1"
                    hint="How many copies to keep running (1–64)."
                />
            </Overridable>
            <Overridable field="autostart">
                <div class="space-y-1.5">
                    <span class="text-on-surface-muted block font-mono text-xs font-medium"
                        >Autostart</span
                    >
                    <!-- h-9.5 matches the Input's height so the toggle sits level with it. -->
                    <label class="flex h-9.5 items-center gap-3">
                        <Toggle checked={autostart} onchange={(c) => (autostart = c)} />
                        <span class="text-on-surface text-sm">Start automatically when applied</span
                        >
                    </label>
                </div>
            </Overridable>
        </div>
    </Card>
</section>

<!-- Restart backoff: how a crashed instance is brought back. -->
<section class="space-y-4">
    <h3
        data-rw-heading
        class="text-on-surface-muted flex items-center gap-2 font-mono text-xs font-medium tracking-[0.14em] uppercase"
    >
        <RefreshCw size={16} /> Restart Backoff
    </h3>
    <Card padding="none">
        <div class="grid grid-cols-1 gap-6 p-6 sm:grid-cols-3">
            <Overridable field="restartDelay">
                <UnitInput
                    label="Restart delay"
                    bind:value={restartDelay}
                    units={durationUnits}
                    defaultUnit={1000}
                    placeholder="Default"
                    hint="Base wait before restarting a crashed instance."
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
                            icon: MoveRight,
                            description: "Same delay between every restart.",
                        },
                        {
                            value: "linear",
                            label: "Linear",
                            icon: MoveRight,
                            description: "Delay grows by a fixed step.",
                        },
                        {
                            value: "exponential",
                            label: "Exponential",
                            icon: TrendingUp,
                            description: "Delay doubles after each restart.",
                        },
                    ]}
                    hint="How the restart delay grows on repeated crashes."
                />
            </Overridable>
            <Overridable field="backoffResetAfter">
                <UnitInput
                    label="Backoff reset"
                    bind:value={backoffResetAfter}
                    units={durationUnits}
                    defaultUnit={1000}
                    placeholder="Default"
                    hint="Healthy uptime after which the restart counter resets."
                />
            </Overridable>
        </div>
        <div class="border-outline-faint border-t p-6">
            <TaskFailures
                bind:failures
                {kind}
                purpose="Decides which instance exits alert as failures."
            />
        </div>
    </Card>
</section>
