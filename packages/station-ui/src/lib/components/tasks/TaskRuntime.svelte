<script lang="ts">
    import { ShieldAlert, Ban, Archive, Terminal, ScrollText } from "@lucide/svelte";
    import type {
        ConcurrencyBehavior,
        RestartPolicy,
        LogOnFull,
        LogStorage,
        TaskKind,
        ServiceRestartBackoff,
        SecretPatch,
        SecretRef,
    } from "./types.js";
    import { Card, Input, Select, DurationInput } from "@runwisp/ui";
    import UnitInput from "./UnitInput.svelte";
    import TaskConcurrency from "./TaskConcurrency.svelte";
    import Overridable from "./Overridable.svelte";
    import ServiceRuntime from "./ServiceRuntime.svelte";
    import TaskReliability from "./TaskReliability.svelte";
    import { ageUnits, byteUnits, HOUR, KiB } from "./runtime-units.js";
    import EnvEditor from "./EnvEditor.svelte";
    import {
        canonPatch,
        fromEnvRows,
        savedSecretNames,
        toEnvRows,
        type EnvRow,
    } from "./env-rows.js";
    import { untrack } from "svelte";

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
        secrets = undefined,
        secretPatch = $bindable(),
        secretCoverage = undefined,
        secretsBlockedReason = undefined,
        readonly = false,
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
        /** The saved secrets' names; read-only. */
        secrets?: SecretRef[];
        /** What a save changes in the secrets; written by the editor. */
        secretPatch?: SecretPatch;
        /** Several runners: how many have each saved secret. */
        secretCoverage?: Record<string, { have: number; of: number }>;
        /** Why runs won't get the secrets (an old daemon); shown under the variables. */
        secretsBlockedReason?: string;
        readonly?: boolean;
        gracefulStop?: number | null;
        logMaxSize?: number | null;
        logOnFull?: LogOnFull;
        logStorage?: LogStorage;
        failures?: string[] | null;
        instances?: number | null;
        autostart?: boolean;
        restartDelay?: number | null;
        restartBackoff?: ServiceRestartBackoff | null;
        backoffResetAfter?: number | null;
        /** Read-only here; the Task/Service switch lives on the Definition tab. */
        kind?: TaskKind;
    }>();

    const isService = $derived(kind === "service");

    // env is a map on the wire and secrets a patch over the saved ones; the
    // editor edits both as rows, written back on every change. Blank keys are
    // dropped. The rows re-seed only when env or the patch changes to
    // something the editor didn't write itself (a reset to the runwisp.toml
    // value, a discard, a save), or the saved secrets change, so a parent
    // update never clobbers an in-progress edit.
    const envKey = (e: typeof env, p: typeof secretPatch) =>
        JSON.stringify(e ?? {}) + canonPatch(p);
    let envRows = $state<EnvRow[]>(untrack(() => toEnvRows(env, secrets, secretPatch)));
    let envWritten = untrack(() => envKey(env, secretPatch));
    let secretsSeen = untrack(() => JSON.stringify(secrets ?? []));
    // Only the rows may re-run the write: assigning a bound prop reads the
    // parent's form, so a tracked write re-ran when the page loaded another
    // copy and put the old rows over its env.
    $effect(() => {
        const rows = $state.snapshot(envRows);
        untrack(() => {
            const next = fromEnvRows(rows, savedSecretNames(secrets));
            envWritten = envKey(next.env, next.secrets);
            env = Object.keys(next.env).length ? next.env : undefined;
            secretPatch = next.secrets;
        });
    });
    $effect(() => {
        const incoming = envKey(env, secretPatch);
        const seen = JSON.stringify(secrets ?? []);
        if (incoming !== envWritten || seen !== secretsSeen) {
            envWritten = incoming;
            secretsSeen = seen;
            envRows = toEnvRows(env, secrets, secretPatch);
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
            data-rw-heading
            class="text-on-surface-muted flex items-center gap-2 font-mono text-xs font-medium tracking-[0.14em] uppercase"
        >
            <Terminal size={16} /> Environment
        </h3>
        <Card padding="none">
            <div class="p-6">
                <Overridable field="env">
                    <EnvEditor
                        label="Environment variables"
                        bind:value={envRows}
                        {readonly}
                        {secretCoverage}
                        blockedReason={secretsBlockedReason}
                        emptyText="No environment variables set."
                    />
                </Overridable>
            </div>
        </Card>
    </section>

    <!-- Logging: output limits and the shutdown window. -->
    <section class="space-y-4">
        <h3
            data-rw-heading
            class="text-on-surface-muted flex items-center gap-2 font-mono text-xs font-medium tracking-[0.14em] uppercase"
        >
            <ScrollText size={16} /> Logging &amp; Shutdown
        </h3>
        <Card padding="none">
            <div class="grid grid-cols-1 gap-6 p-6 sm:grid-cols-2">
                <Overridable field="logMaxSize">
                    <UnitInput
                        label="Log size cap"
                        bind:value={logMaxSize}
                        units={byteUnits}
                        defaultUnit={KiB ** 2}
                        placeholder="Default (100 MB)"
                        hint="Max log size per run."
                    />
                </Overridable>
                <Overridable field="logOnFull">
                    <Select
                        label="On log overflow"
                        bind:value={logOnFull}
                        placeholder="Drop old (default)"
                        options={[
                            {
                                value: "drop_new",
                                label: "Drop new",
                                icon: Ban,
                                description: "Discard new log lines once the cap is hit.",
                            },
                            {
                                value: "drop_old",
                                label: "Drop old",
                                icon: Archive,
                                description: "Evict oldest lines to make room.",
                            },
                            {
                                value: "kill",
                                label: "Kill task",
                                icon: ShieldAlert,
                                description: "Terminate the run when the cap is hit.",
                            },
                        ]}
                        hint="What to do when the log cap is reached."
                    />
                </Overridable>
                <Overridable field="logStorage">
                    <Select
                        label="Log storage"
                        bind:value={logStorage}
                        options={[
                            {
                                value: "inherit",
                                label: "Organization default",
                                description: "Follow the organization's log storage setting.",
                            },
                            {
                                value: "archive",
                                label: "Upload when finished",
                                description: "The runner uploads the log once the run ends.",
                            },
                            {
                                value: "stream",
                                label: "Upload while running",
                                description:
                                    "The runner also uploads new output every few seconds, so the log survives losing the runner.",
                            },
                            {
                                value: "runner",
                                label: "Keep on runner",
                                description:
                                    "Nothing is uploaded; logs are read from the runner while it is online.",
                            },
                        ]}
                        hint="Where this task's logs are kept."
                    />
                </Overridable>
                <Overridable field="gracefulStop">
                    <DurationInput
                        label="Graceful stop"
                        bind:value={gracefulStop}
                        placeholder="Default (5s)"
                        hint="Time a stopping run gets after SIGTERM before SIGKILL."
                    />
                </Overridable>
            </div>
        </Card>
    </section>

    <!-- Retention: how long run history is kept. -->
    <section class="space-y-4">
        <h3
            data-rw-heading
            class="text-on-surface-muted flex items-center gap-2 font-mono text-xs font-medium tracking-[0.14em] uppercase"
        >
            <Archive size={16} /> Retention
        </h3>
        <Card padding="none">
            <div class="space-y-4 p-6">
                <Overridable
                    field={["retentionInterval", "retentionRuns"]}
                    class="grid grid-cols-1 gap-6 sm:grid-cols-2"
                >
                    <UnitInput
                        label="Keep for"
                        bind:value={retentionInterval}
                        units={ageUnits}
                        defaultUnit={24 * HOUR}
                        placeholder="No age limit"
                    />
                    <Input
                        type="number"
                        min="0"
                        label="Max runs"
                        bind:value={retentionRuns}
                        placeholder={retentionInterval ? "No count limit" : "Organization default"}
                    />
                </Overridable>
                <p class="text-on-surface-muted text-sm">{retentionSummary}</p>
            </div>
        </Card>
    </section>
</div>
