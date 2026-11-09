<script lang="ts">
    import { ShieldAlert, Ban, Archive, Terminal, ScrollText } from "@lucide/svelte";
    import type {
        ConcurrencyBehavior,
        RestartPolicy,
        LogOnFull,
        LogStorage,
        TaskKind,
        ServiceRestartBackoff,
    } from "./types.js";
    import { Card, Input, Select, DurationInput } from "@runwisp/ui";
    import UnitInput from "./UnitInput.svelte";
    import TaskConcurrency from "./TaskConcurrency.svelte";
    import Overridable from "./Overridable.svelte";
    import ServiceRuntime from "./ServiceRuntime.svelte";
    import TaskReliability from "./TaskReliability.svelte";
    import { ageUnits, byteUnits, HOUR, KiB } from "./runtime-units.js";
    import KeyValueCollection, { type KeyValue } from "./script-editor/KeyValueCollection.svelte";

    let {
        concurrencyLimit = $bindable(),
        timeout = $bindable(),
        concurrencyBehavior = $bindable(),
        maxQueueSize = $bindable(),
        restartPolicy = $bindable(),
        maxRetries = $bindable(),
        retryDelay = $bindable(),
        retryBackoff = $bindable(),
        retentionInterval = $bindable(),
        retentionRuns = $bindable(),
        env = $bindable(),
        gracefulStop = $bindable(),
        logMaxSize = $bindable(),
        logOnFull = $bindable(),
        logStorage = $bindable(),
        failures = $bindable(),
        instances = $bindable(),
        autostart = $bindable(),
        restartDelay = $bindable(),
        restartBackoff = $bindable(),
        backoffResetAfter = $bindable(),
        kind = undefined,
    } = $props<{
        concurrencyLimit: number | null;
        timeout: number | null;
        concurrencyBehavior: ConcurrencyBehavior;
        maxQueueSize: number | null;
        restartPolicy: RestartPolicy;
        maxRetries: number | null;
        retryDelay: number | null;
        retryBackoff: "linear" | "exponential" | null;
        retentionInterval: number | null;
        retentionRuns: number | null;
        env?: Record<string, string>;
        gracefulStop?: number | null;
        logMaxSize?: number | null;
        logOnFull?: LogOnFull;
        logStorage?: LogStorage;
        failures?: string[];
        instances?: number | null;
        autostart?: boolean;
        restartDelay?: number | null;
        restartBackoff?: ServiceRestartBackoff | null;
        backoffResetAfter?: number | null;
        /** Read-only here; the Task/Service switch lives on the Definition tab. */
        kind?: TaskKind;
    }>();

    const isService = $derived(kind === "service");

    // env is a map on the wire; the editor edits it as key/value rows, written
    // back to `env` on every change. Blank keys are dropped. The rows re-seed
    // only when `env` changes to something the editor didn't write itself (a
    // reset to the runwisp.toml value), so a parent update never clobbers an
    // in-progress edit.
    const toEnvRows = (m: Record<string, string> | undefined): KeyValue[] =>
        Object.entries(m ?? {}).map(([key, value]) => ({ key, value: String(value) }));
    let envRows = $state<KeyValue[]>(toEnvRows(env));
    let envWritten = JSON.stringify(env ?? {});
    $effect(() => {
        const next: Record<string, string> = {};
        for (const row of envRows) {
            const key = row.key.trim();
            if (key) next[key] = row.value;
        }
        envWritten = JSON.stringify(next);
        env = Object.keys(next).length ? next : undefined;
    });
    $effect(() => {
        const incoming = JSON.stringify(env ?? {});
        if (incoming !== envWritten) {
            envWritten = incoming;
            envRows = toEnvRows(env);
        }
    });

    // Mirrors the scheduler's retention rule: a task's own limits win, an
    // age alone lifts the count limit, and the org default covers a task
    // that set neither.
    const retentionSummary = $derived.by(() => {
        const age = retentionInterval && retentionInterval > 0 ? retentionInterval : null;
        const runs = retentionRuns ?? null;
        let ageText = "";
        if (age) {
            const u = ageUnits.findLast((x) => age % x.value === 0) ?? ageUnits[0]!;
            const n = age / u.value;
            const name = u.label.toLowerCase();
            ageText = `${n} ${n === 1 ? name.slice(0, -1) : name}`;
        }
        const runsText = runs ? `${runs.toLocaleString()} ${runs === 1 ? "run" : "runs"}` : "";
        if (age && runs)
            return `Runs older than ${ageText} are deleted, and only the newest ${runsText} are kept.`;
        if (age)
            return `Runs older than ${ageText} are deleted. There is no limit on how many are kept.`;
        if (runs) return `Only the newest ${runsText} are kept; older ones are deleted.`;
        if (runs === 0) return "Every run is kept forever.";
        return "No limits are set, so the organization's default applies (see Organization settings).";
    });
</script>

<div class="max-w-4xl space-y-8">
    {#if isService}
        <ServiceRuntime
            bind:instances
            bind:autostart
            bind:restartDelay
            bind:restartBackoff
            bind:backoffResetAfter
            bind:failures
            {kind}
        />
    {:else}
        <!-- Concurrency: how many run at once and what happens at the limit. -->
        <TaskConcurrency
            bind:concurrencyLimit
            bind:timeout
            bind:concurrencyBehavior
            bind:maxQueueSize
        />

        <TaskReliability
            bind:restartPolicy
            bind:maxRetries
            bind:retryDelay
            bind:retryBackoff
            bind:failures
            {kind}
        />
    {/if}

    <!-- Environment: overlaid on every run's process env (tasks and services). -->
    <section class="space-y-4">
        <h3
            class="text-on-surface-muted flex items-center gap-2 text-sm font-semibold tracking-wider uppercase"
        >
            <Terminal size={16} /> Environment
        </h3>
        <Card>
            <div class="p-6">
                <Overridable field="env">
                    <KeyValueCollection
                        label="Environment variables"
                        bind:value={envRows}
                        keyPlaceholder="NAME"
                        valuePlaceholder="value"
                        hint="Overlaid on the process environment for every run of this task."
                        emptyText="No environment variables set."
                    />
                </Overridable>
            </div>
        </Card>
    </section>

