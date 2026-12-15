<script lang="ts">
    import SectionHeading from "../SectionHeading.svelte";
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
        <SectionHeading>Environment</SectionHeading>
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
        <SectionHeading>Logging and shutdown</SectionHeading>
        <Card padding="none">
            <div class="grid grid-cols-1 gap-6 p-6 sm:grid-cols-2">
                <Overridable field="logMaxSize">
                    <UnitInput
                        label="Log size cap"
                        bind:value={logMaxSize}
                        units={byteUnits}
                        defaultUnit={KiB ** 2}
                        placeholder="Default (100 MB)"
                    />
                </Overridable>
                <Overridable field="logOnFull">
                    <Select
                        label="On log overflow"
                        bind:value={logOnFull}
                        placeholder="Drop old (default)"
                        options={[
                            { value: "drop_new", label: "Drop new" },
                            { value: "drop_old", label: "Drop old" },
                            { value: "kill", label: "Stop the run" },
                        ]}
                    />
                </Overridable>
                <Overridable field="logStorage">
                    <Select
                        label="Log storage"
                        bind:value={logStorage}
                        options={[
                            { value: "inherit", label: "Organization default" },
                            { value: "archive", label: "Upload when finished" },
                            { value: "stream", label: "Upload while running" },
                            { value: "runner", label: "Keep on runner" },
                        ]}
                    />
                </Overridable>
                <Overridable field="gracefulStop">
                    <DurationInput
                        label="Graceful stop"
                        bind:value={gracefulStop}
                        placeholder="Default (5s)"
                    />
                </Overridable>
            </div>
        </Card>
    </section>

    <!-- Retention: how long run history is kept. -->
    <section class="space-y-4">
        <SectionHeading>Retention</SectionHeading>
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
            </div>
        </Card>
    </section>
</div>
