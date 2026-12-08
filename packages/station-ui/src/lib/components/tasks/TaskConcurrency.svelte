<!-- Concurrency section of the Runtime tab: how many runs at once and what
     happens at the limit. -->
<script lang="ts">
    import { Layers, Clock, Ban, CircleX } from "@lucide/svelte";
    import type { ConcurrencyBehavior } from "./types.js";
    import Overridable from "./Overridable.svelte";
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
        { value: "queue", label: "Queue", icon: Clock, activeText: "text-on-surface" },
        { value: "skip", label: "Skip", icon: Ban, activeText: "text-danger" },
        { value: "terminate", label: "Terminate", icon: CircleX, activeText: "text-warning" },
    ] as const;

    const behaviorHint: Record<ConcurrencyBehavior, string> = {
        queue: "New runs wait in a pending state until a slot frees up.",
        skip: "New runs are immediately rejected with a 'skipped' status.",
        terminate: "The oldest queued (or running) run is cancelled to make room for the new one.",
    };
    // Resolve the hint in script scope: reading the bindable directly as a Record
    // index in the template widens it to `any` (a svelte-check quirk).
    const currentBehaviorHint = $derived(behaviorHint[concurrencyBehavior as ConcurrencyBehavior]);
</script>

<section class="space-y-4">
    <h3
        data-rw-heading
        class="text-on-surface-muted flex items-center gap-2 font-mono text-xs font-medium tracking-[0.14em] uppercase"
    >
        <Layers size={16} /> Concurrency &amp; Limits
    </h3>
    <Card padding="none">
        <div class="space-y-8 p-6">
            <div class="grid grid-cols-1 gap-6 sm:grid-cols-2">
                <Overridable field="concurrencyLimit">
                    <Input
                        type="number"
                        label="Max concurrent runs"
                        bind:value={concurrencyLimit}
                        placeholder="Unlimited"
                        hint="Across all daemons; with fan-out each daemon's run takes a slot. Empty for unlimited."
                    />
                </Overridable>
                <Overridable field="timeout">
                    <DurationInput
                        label="Timeout"
                        bind:value={timeout}
                        placeholder="None"
                        hint="Force kill after this duration."
                    />
                </Overridable>
            </div>

            <Overridable field="concurrencyBehavior" class="space-y-3">
                <div class="text-on-surface text-sm font-medium">When the limit is reached</div>
                <div class="bg-surface-sunken flex rounded-[3px] p-1">
                    {#each behaviors as b (b.value)}
                        {@const Icon = b.icon}
                        {@const active = concurrencyBehavior === b.value}
                        <button
                            type="button"
                            class={[
                                "flex flex-1 items-center justify-center gap-2 rounded-[3px] py-2 text-sm font-medium",
                                active
                                    ? `bg-surface-raised ${b.activeText} shadow-sm`
                                    : "text-on-surface-muted hover:text-on-surface",
                            ]}
                            onclick={() => (concurrencyBehavior = b.value)}
                        >
                            <Icon size={16} />
                            {b.label}
                        </button>
                    {/each}
                </div>
                <p class="text-on-surface-muted px-1 text-xs">
                    {currentBehaviorHint}
                </p>
            </Overridable>

            <Overridable field="maxQueueSize">
                <Input
                    type="number"
                    label="Max queue size"
                    bind:value={maxQueueSize}
                    placeholder="1"
                    min={0}
                    hint="Cap on waiting runs of this task. Empty means 1, 0 means unlimited. When the backlog is full, the behavior above decides what gives."
                />
            </Overridable>
        </div>
    </Card>
</section>
