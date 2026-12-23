<script lang="ts">
    import { toastFailure } from "../../utils/toast-failure.js";
    import { RotateCcw } from "@lucide/svelte";
    import { Alert, Button, Card, Checkbox, Input, SearchInput, Textarea } from "@runwisp/ui";
    import { getTaskOverrides } from "./overrides.js";
    import { untrack } from "svelte";
    import { plural } from "@runwisp/station-common";
    import TaskScriptEditor from "./TaskScriptEditor.svelte";
    import TomlScript from "./TomlScript.svelte";
    import Overridable from "./Overridable.svelte";
    import OptionCards from "./OptionCards.svelte";
    import SectionHeading from "../SectionHeading.svelte";
    import { containerRefusal, type TaskExecutionType } from "./task-script-schema.js";
    import type { TaskEditFields } from "./task-detail-state.js";
    import type { TaskRunner } from "./types.js";
    import { runnerStatus } from "../runners/presence.js";
    import type { RunnerCapabilities } from "../runners/types.js";

    let {
        form = $bindable(),
        runnerId,
        runnerIds = $bindable([]),
        editableRunner = false,
        runners,
        onSearchRunners,
        resolvedScript = null,
        fromToml = false,
        readonly = false,
        takenRunners = [],
        variableNames = [],
        onDropScript,
    } = $props<{
        form: TaskEditFields;
        /** The task's runner, shown read-only when the runner isn't editable. */
        runnerId?: string;
        /** The runners picked when editableRunner: the task is created on each. */
        runnerIds?: string[];
        editableRunner?: boolean;
        runners: TaskRunner[];
        /** With editableRunner: searches the runners; the host replaces runners. */
        onSearchRunners?: (query: string) => unknown;
        /** A runwisp.toml task's command, as its runner resolved it. */
        resolvedScript?: unknown;
        /** A runwisp.toml task: its name and kind follow the TOML. */
        fromToml?: boolean;
        /** View only: every control is locked, the script editor included. */
        readonly?: boolean;
        /**
         * Adding a task to more runners: the runners it is on already (locked
         * in the picker); its name is locked too, since the name makes it one task.
         */
        takenRunners?: string[];
        /** The task's variables, offered as ${NAME} in an HTTP request. */
        variableNames?: { name: string; secret: boolean }[];
        /** Drops an unsaved script override of a runwisp.toml task. */
        onDropScript?: () => void;
    }>();
    const adding = $derived(takenRunners.length > 0);

    // A runwisp.toml task's script override: unsaved, going back just drops
    // it; saved, the server resets it and the page reloads the TOML's command.
    const overrides = getTaskOverrides();
    const scriptSaved = $derived(overrides?.fields.includes("script") ?? false);
    const canRevertScript = $derived(!readonly && (!scriptSaved || !!overrides?.reset));
    let reverting = $state(false);
    async function revertScript() {
        if (!scriptSaved) {
            onDropScript?.();
            return;
        }
        if (!overrides?.reset || reverting) return;
        reverting = true;
        try {
            await overrides.reset(["script"]);
        } catch (err) {
            toastFailure(err, "Failed to reset");
        } finally {
            reverting = false;
        }
    }

    const selectedRunners = $derived(
        runners.filter((r: TaskRunner) =>
            editableRunner ? runnerIds.includes(r.id) : r.id === runnerId,
        ),
    );
    const isService = $derived(form.kind === "service");

    // On a task on several runners, a rename on some of them splits those
    // copies off; on all of them it renames the task.
    const copyScope = $derived(overrides?.scope);
    const renameHint = $derived.by(() => {
        if (!copyScope || form.name === copyScope.name) return undefined;
        const { selected, copies } = copyScope;
        if (selected.length === copies.length) return "Renames it on every runner.";
        return `Renames it on ${selected.join(", ")} only; ${selected.length === 1 ? "it becomes" : "they become"} a separate task.`;
    });

    // The selected runners' advertised container support: any one saying no
    // disables the Container tab; all saying yes earn the "recommended" hint.
    const containerCaps: (RunnerCapabilities["container"] | undefined)[] = $derived(
        selectedRunners.map((r: TaskRunner) => r.capabilities?.container),
    );
    const noContainer = $derived(containerCaps.find((c) => c && !c.available));
    const noContainerRunners = $derived(containerRefusal(selectedRunners));
    const composeCaps: (RunnerCapabilities["compose"] | undefined)[] = $derived(
        selectedRunners.map((r: TaskRunner) => r.capabilities?.compose),
    );
    const noCompose = $derived(composeCaps.find((c) => c && !c.available));
    const availability = $derived({
        ...(noContainer
            ? {
                  container: {
                      disabled: true,
                      // Named: with several runners picked, "this runner" is none of them.
                      reason: noContainer.reason
                          ? `${noContainerRunners}: ${noContainer.reason}`
                          : `${noContainerRunners}.`,
                  },
              }
            : {}),
        ...(noCompose
            ? {
                  compose: {
                      disabled: true,
                      reason: noCompose.reason || "This runner can't run Docker Compose.",
                  },
              }
            : {}),
    });

    // Usable runners first (online before offline), runners that refuse
    // Station tasks last.
    const rank = (r: TaskRunner) => (r.stationDispatch === false ? 2 : r.online === false ? 1 : 0);
    const runnerOptions = $derived(
        [...runners]
            .sort((a: TaskRunner, b: TaskRunner) => rank(a) - rank(b))
            .map((r: TaskRunner) => ({
                value: r.id,
                label: r.id,
                description: takenRunners.includes(r.id)
                    ? "Already has this task"
                    : r.stationDispatch === false
                      ? "Station dispatch is off: restart its daemon with RUNWISP_ALLOW=station-defaults"
                      : [
                            r.online === undefined
                                ? ""
                                : runnerStatus(r.enabled !== false, r.online, r.lastSeenAt).label,
                            r.taskCount === undefined ? "" : plural(r.taskCount, "task"),
                        ]
                            .filter(Boolean)
                            .join(" · ") || undefined,
                disabled: r.stationDispatch === false || takenRunners.includes(r.id),
            })),
    );
    let runnerQuery = $state("");
    // SearchInput debounces; the host answers by replacing runners.
    let searchedQuery = "";
    $effect(() => {
        if (runnerQuery === searchedQuery) return;
        searchedQuery = runnerQuery;
        untrack(() => onSearchRunners?.(runnerQuery));
    });

    // Whether a run goes to one or all of a runner's daemons only matters
    // where a runner has several (or how many isn't known). A task that fans
    // out, or overrides its TOML, shows it anyway; switching fan-out off keeps
    // the choice on screen, so it can be switched back.
    let fannedOut = $state(false);
    $effect(() => {
        if (form.distribution === "fan-out") fannedOut = true;
    });
    const showDistribution = $derived.by(() => {
        if (isService) return false;
        if (fannedOut || form.distribution === "fan-out") return true;
        if (overrides?.fields.includes("distribution")) return true;
        const ids: string[] = editableRunner ? runnerIds : (copyScope?.selected ?? [runnerId]);
        return ids.some(
            (id) => (runners.find((r: TaskRunner) => r.id === id)?.activeConnections ?? 2) > 1,
        );
    });

    // Two execution shapes. A task runs to completion (schedule/trigger/manual);
    // a service is kept alive by the runner's daemon. The choice reshapes the
    // Scheduling and Runtime tabs, so it leads the definition.
    const kinds = [
        { value: "task", label: "Task" },
        { value: "service", label: "Service" },
    ] as const;

    const distributions = [
        { value: "load-balanced", label: "Load balanced" },
        { value: "fan-out", label: "Fan out" },
    ] as const;
</script>

<div class="max-w-4xl space-y-8">
    <!-- A disabled fieldset locks the controls for a read-only viewer; the
         script editor sits outside it (its tabs must stay clickable) and takes
         readonly itself. -->
    <fieldset disabled={readonly} class="min-w-0 space-y-8">
        <!-- Type: the leading decision; reshapes Scheduling + Runtime. -->
        <section class="space-y-4">
            <SectionHeading>Type</SectionHeading>
            <Overridable field="kind">
                <OptionCards
                    label="Type"
                    options={kinds}
                    bind:value={() => (isService ? "service" : "task"), (v) => (form.kind = v)}
                    disabled={fromToml}
                    hint={fromToml ? "Set in the runner's runwisp.toml" : undefined}
                />
            </Overridable>
        </section>

        <!-- Details: what this task is called. -->
        <section class="space-y-4">
            <SectionHeading>Details</SectionHeading>
            <Card padding="none">
                <div class="space-y-6 p-6">
                    <div class="grid grid-cols-1 gap-6 sm:grid-cols-2">
                        <Input
                            label="Name"
                            bind:value={form.name}
                            placeholder="e.g. nightly-backup"
                            disabled={fromToml || adding}
                            hint={fromToml
                                ? "Set in the runner's runwisp.toml. Rename it there; the task keeps its runs."
                                : adding
                                  ? "The same name on each runner makes it one task."
                                  : renameHint}
                        />
                        <Overridable field="group">
                            <Input label="Group" bind:value={form.group} placeholder="(none)" />
                        </Overridable>
                    </div>
                    <Overridable field="description">
                        <Textarea label="Description" bind:value={form.description} rows={2} />
                    </Overridable>

                    <!-- Where it runs: which runner, and whether a run goes to one
                         or all its daemons. Part of the same card, not one of its own. -->
                    {#if editableRunner && runnerOptions.length === 0 && !runnerQuery}
                        <p class="text-on-surface-muted text-sm">
                            <a
                                href="/runners/connect"
                                class="text-primary font-medium hover:underline">Connect a runner</a
                            > first.
                        </p>
                    {:else if editableRunner}
                        <fieldset>
                            <legend
                                class="text-on-surface-muted mb-1.5 block font-mono text-xs font-medium"
                            >
                                Runners
                            </legend>
                            {#if onSearchRunners}
                                <div class="mb-2">
                                    <SearchInput bind:value={runnerQuery} placeholder="Search" />
                                </div>
                            {/if}
                            {#if runnerOptions.length === 0}
                                <p class="text-on-surface-muted py-2 text-sm">No runners match.</p>
                            {/if}
                            <div
                                class="border-outline divide-outline-faint max-h-64 divide-y overflow-y-auto rounded-[3px] border"
                            >
                                {#each runnerOptions as option (option.value)}
                                    <Checkbox
                                        class="flex w-full p-3"
                                        label={option.label}
                                        description={option.description}
                                        disabled={option.disabled}
                                        checked={runnerIds.includes(option.value)}
                                        onchange={(
                                            e: Event & { currentTarget: HTMLInputElement },
                                        ) =>
                                            (runnerIds = e.currentTarget.checked
                                                ? [...runnerIds, option.value]
                                                : runnerIds.filter(
                                                      (id: string) => id !== option.value,
                                                  ))}
                                    />
                                {/each}
                            </div>
                        </fieldset>
                    {:else}
                        <p class="text-on-surface-muted text-sm">
                            Runs on
                            <span class="text-on-surface font-mono"
                                >{copyScope ? copyScope.selected.join(", ") : runnerId}</span
                            >
                        </p>
                    {/if}

                    {#if showDistribution}
                        <Overridable field="distribution">
                            <OptionCards
                                label="Distribution"
                                showLabel
                                options={distributions}
                                bind:value={form.distribution}
                            />
                        </Overridable>
                    {/if}
                </div>
            </Card>
        </section>
    </fieldset>

    <!-- Script: the work itself, the centrepiece of the definition. -->
    <section class="space-y-4">
        <SectionHeading>Script</SectionHeading>
        <Overridable field="script">
            <!-- No script: the task runs its TOML's command. -->
            {#if fromToml && !form.script}
                <TomlScript
                    runnerId={runnerId ?? ""}
                    resolved={resolvedScript}
                    {readonly}
                    onOverride={(execution) => (form.script = JSON.stringify(execution, null, 2))}
                />
            {:else}
                {#if fromToml}
                    <Alert variant="warning">
                        {scriptSaved
                            ? "Overrides the command in runwisp.toml."
                            : "Overrides the command in runwisp.toml once you save."}
                        {#snippet actions()}
                            {#if canRevertScript}
                                <Button
                                    variant="secondary"
                                    size="sm"
                                    onclick={revertScript}
                                    loading={reverting}
                                >
                                    {#snippet icon()}<RotateCcw size={14} />{/snippet}
                                    Back to runwisp.toml
                                </Button>
                            {/if}
                        {/snippet}
                    </Alert>
                {/if}
                <TaskScriptEditor
                    bind:value={form.script}
                    class="min-h-[500px]"
                    executionAvailability={availability}
                    recommendContainer={containerCaps.length > 0 &&
                        containerCaps.every((c) => c?.available === true)}
                    {readonly}
                    {variableNames}
                    revert={fromToml && canRevertScript
                        ? { label: "Back to runwisp.toml", run: revertScript }
                        : undefined}
                />
            {/if}
        </Overridable>
    </section>
</div>
