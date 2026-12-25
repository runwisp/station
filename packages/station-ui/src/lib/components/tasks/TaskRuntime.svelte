<script lang="ts">
    import SectionHeading from "../SectionHeading.svelte";
    import type { SecretRef } from "./types.js";
    import type { TaskEditFields } from "./task-detail-state.js";
    import { Card, Input, Select } from "@runwisp/ui";
    import DurationField from "../DurationField.svelte";
    import UnitInput from "../UnitInput.svelte";
    import TaskConcurrency from "./TaskConcurrency.svelte";
    import Overridable from "./Overridable.svelte";
    import ServiceRuntime from "./ServiceRuntime.svelte";
    import TaskReliability from "./TaskReliability.svelte";
    import { byteUnits, KiB } from "./runtime-units.js";
    import EnvEditor from "./EnvEditor.svelte";
    import {
        canonPatch,
        envProblem,
        fromEnvRows,
        savedSecretNames,
        toEnvRows,
        type EnvRow,
    } from "./env-rows.js";
    import { countError } from "./form-problem.js";
    import { untrack } from "svelte";

    let {
        form = $bindable(),
        secrets,
        secretCoverage,
        secretsBlockedReason,
        readonly = false,
    }: {
        /** Its kind is read-only here; the Task/Service switch lives on the Definition tab. */
        form: TaskEditFields;
        /** The saved secrets' names; read-only. */
        secrets?: SecretRef[];
        /** Several runners: how many have each saved secret. */
        secretCoverage?: Record<string, { have: number; of: number }>;
        /** Why runs won't get the secrets (an old daemon); shown under the variables. */
        secretsBlockedReason?: string;
        readonly?: boolean;
    } = $props();

    const isService = $derived(form.kind === "service");

    // env is a map on the wire and secrets a patch over the saved ones; the
    // editor edits both as rows, written back on every change. Rows a map can't
    // hold (a name used twice, a value without one) go along in envRows, so
    // they block the save and survive a tab switch. The rows re-seed only when
    // env or the patch changes to something the editor didn't write itself (a
    // reset to the runwisp.toml value, a discard, a save), or the saved secrets
    // change, so a parent update never clobbers an in-progress edit.
    const envKey = (f: Pick<TaskEditFields, "env" | "secretPatch" | "envRows">) =>
        JSON.stringify(f.env ?? {}) + canonPatch(f.secretPatch) + !!f.envRows;
    let envRows = $state<EnvRow[]>(
        untrack(
            () => $state.snapshot(form.envRows) ?? toEnvRows(form.env, secrets, form.secretPatch),
        ),
    );
    let envWritten = untrack(() => envKey(form));
    let secretsSeen = untrack(() => JSON.stringify(secrets ?? []));
    // Only the rows may re-run the write: assigning to the form reads it,
    // so a tracked write re-ran when the page loaded another copy and put the
    // old rows over its env.
    $effect(() => {
        const rows = $state.snapshot(envRows);
        untrack(() => {
            const next = fromEnvRows(rows, savedSecretNames(secrets));
            const kept = envProblem(rows) ? rows : undefined;
            envWritten = envKey({ env: next.env, secretPatch: next.secrets, envRows: kept });
            form.env = Object.keys(next.env).length ? next.env : undefined;
            form.secretPatch = next.secrets;
            form.envRows = kept;
        });
    });
    $effect(() => {
        const incoming = envKey(form);
        const seen = JSON.stringify(secrets ?? []);
        if (incoming !== envWritten || seen !== secretsSeen) {
            envWritten = incoming;
            secretsSeen = seen;
            envRows = toEnvRows(form.env, secrets, form.secretPatch);
        }
    });
</script>

<div class="max-w-4xl space-y-8">
    {#if isService}
        <ServiceRuntime bind:form />
    {:else}
        <!-- Concurrency: how many run at once and what happens at the limit. -->
        <TaskConcurrency bind:form />

        <TaskReliability bind:form />
    {/if}

    <!-- Environment: overlaid on every run's process env (tasks and services). -->
    <section class="space-y-4">
        <SectionHeading>Environment</SectionHeading>
        <Card padding="none">
            <div class="p-6">
                <Overridable field="env">
                    <EnvEditor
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
                        bind:value={form.logMaxSize}
                        units={byteUnits}
                        defaultUnit={KiB ** 2}
                        placeholder="Default (100 MB)"
                    />
                </Overridable>
                <Overridable field="logOnFull">
                    <Select
                        label="On log overflow"
                        bind:value={form.logOnFull}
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
                        bind:value={form.logStorage}
                        options={[
                            { value: "inherit", label: "Organization default" },
                            { value: "archive", label: "Upload when finished" },
                            { value: "stream", label: "Upload while running" },
                            { value: "runner", label: "Keep on runner" },
                        ]}
                    />
                </Overridable>
                <Overridable field="gracefulStop">
                    <DurationField
                        label="Graceful stop"
                        bind:value={form.gracefulStop}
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
                    <DurationField
                        label="Keep for"
                        bind:value={form.retentionInterval}
                        units={["minutes", "hours", "days"]}
                        defaultUnit="days"
                        placeholder="No age limit"
                    />
                    <Input
                        type="number"
                        min={1}
                        label="Max runs"
                        bind:value={form.retentionRuns}
                        bind:error={() => countError("retentionRuns", form.retentionRuns), () => {}}
                        placeholder={form.retentionInterval
                            ? "No count limit"
                            : "Organization default"}
                    />
                </Overridable>
            </div>
        </Card>
    </section>
</div>
