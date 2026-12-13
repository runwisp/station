<script lang="ts">
    import { toastFailure } from "../../utils/toast-failure.js";
    import {
        Network,
        Server,
        Zap,
        Infinity as InfinityIcon,
        ArrowLeftRight,
        FileText,
        Terminal,
        Shapes,
        Pin,
        RotateCcw,
    } from "@lucide/svelte";
    import { Button, Card, Checkbox, Input, SearchInput, Textarea } from "@runwisp/ui";
    import { toast } from "@runwisp/ui/utils/toast.svelte.js";
    import { getTaskOverrides } from "./overrides.js";
    import { untrack } from "svelte";
    import TaskScriptEditor from "./TaskScriptEditor.svelte";
    import TomlScript from "./TomlScript.svelte";
    import Overridable from "./Overridable.svelte";
    import { containerRefusal, type TaskExecutionType } from "./task-script-schema.js";
    import type { TaskKind, TaskDistribution, TaskRunner } from "./types.js";
    import type { RunnerCapabilities } from "../runners/types.js";

    let {
        name = $bindable(),
        group = $bindable(),
        description = $bindable(),
        runnerId = $bindable(),
        runnerIds = $bindable([]),
        kind = $bindable(),
        distribution = $bindable(),
        editableRunner = false,
        script = $bindable(),
        runners,
        onSearchRunners,
        resolvedScript = null,
        executionAvailability = {},
        fromToml = false,
        readonly = false,
        takenRunners = [],
        variableNames = [],
    } = $props<{
        name: string;
        group?: string;
        description?: string;
        /** The task's runner, shown read-only when the runner isn't editable. */
        runnerId?: string;
        /** The runners picked when editableRunner: the task is created on each. */
        runnerIds?: string[];
        kind?: TaskKind;
        distribution: TaskDistribution;
        editableRunner?: boolean;
        script: string;
        runners: TaskRunner[];
        /** With editableRunner: searches the runners; the host replaces runners. */
        onSearchRunners?: (query: string) => unknown;
        /** A runwisp.toml task's command, as its runner resolved it. */
        resolvedScript?: unknown;
        executionAvailability?: Partial<
            Record<TaskExecutionType, { disabled?: boolean; reason?: string }>
        >;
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
            script = "";
            return;
        }
        if (!overrides?.reset || reverting) return;
        reverting = true;
        try {
            await overrides.reset(["script"]);
            toast.success("Back to the runwisp.toml command.");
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
    const isService = $derived(kind === "service");

    // On a task on several runners, a rename on some of them splits those
    // copies off; on all of them it renames the task.
    const copyScope = $derived(overrides?.scope);
    const renameHint = $derived.by(() => {
        if (!copyScope || name === copyScope.name)
            return "Required. A short, unique name used in lists, logs and the API.";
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
        ...executionAvailability,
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
                      ? "Station dispatch is off: only runs tasks from its runwisp.toml"
                      : [
                            r.online === true ? "Online" : r.online === false ? "Offline" : "",
                            r.taskNames
                                ? `${r.taskNames.length} task${r.taskNames.length !== 1 ? "s" : ""}`
                                : "",
                        ]
                            .filter(Boolean)
                            .join(" · ") || undefined,
                disabled: r.stationDispatch === false || takenRunners.includes(r.id),
            })),
    );
    const hasBlockedRunner = $derived(runners.some((r: TaskRunner) => r.stationDispatch === false));
    let runnerQuery = $state("");
    // SearchInput debounces; the host answers by replacing runners.
    let searchedQuery = "";
    $effect(() => {
        if (runnerQuery === searchedQuery) return;
        searchedQuery = runnerQuery;
        untrack(() => onSearchRunners?.(runnerQuery));
    });

    // Two execution shapes. A task runs to completion (schedule/trigger/manual);
    // a service is kept alive by the runner's daemon. The choice reshapes the
    // Scheduling and Runtime tabs, so it leads the definition.
    const kinds = [
        {
            value: "task",
            label: "Task",
            description: "Run-to-completion. Fires on a schedule, a trigger, or manually.",
            icon: Zap,
        },
        {
            value: "service",
            label: "Service",
            description:
                "Always-on. The runner's daemon keeps the desired number of instances alive and restarts them on exit.",
            icon: InfinityIcon,
        },
    ] as const;

    const distributions = [
        {
            value: "load-balanced",
            label: "Load balanced",
            description: "Each run goes to one of the runner's daemons. Right for most tasks.",
            icon: Zap,
        },
        {
            value: "fan-out",
            label: "Fan out",
            description:
                "Each run goes to every connected daemon, for work each machine does itself.",
            icon: Network,
        },
    ] as const;
</script>

<div class="max-w-4xl space-y-8">
    <!-- A disabled fieldset locks the controls for a read-only viewer; the
         script editor sits outside it (its tabs must stay clickable) and takes
         readonly itself. -->
    <fieldset disabled={readonly} class="min-w-0 space-y-8">
        <!-- Type: the leading decision; reshapes Scheduling + Runtime. -->
        <section class="space-y-4">
            <h3
                data-rw-heading
                class="text-on-surface-muted flex items-center gap-2 font-mono text-xs font-medium tracking-[0.14em] uppercase"
            >
                <Shapes size={16} /> Type
            </h3>
            <Overridable field="kind" class="grid grid-cols-1 gap-4 md:grid-cols-2">
                {#each kinds as option (option.value)}
                    {@const Icon = option.icon}
                    {@const active = isService === (option.value === "service")}
                    <button
                        type="button"
                        class={[
                            "relative flex flex-col gap-2 rounded-[3px] border p-4 text-left",
                            active
                                ? "bevel-primary border-transparent"
                                : "border-outline bg-surface-raised",
                            fromToml ? "cursor-not-allowed" : "hover:border-primary",
                            fromToml && !active && "opacity-50",
                        ]}
                        disabled={fromToml}
                        title={fromToml ? "Set in the runner's runwisp.toml" : undefined}
                        onclick={() => (kind = option.value)}
                    >
                        <div
                            class={[
                                "text-primary flex h-8 w-8 items-center justify-center rounded-full",
                                active ? "bg-surface-raised" : "bg-surface-sunken",
                            ]}
                        >
                            <Icon size={18} />
                        </div>
                        <div>
                            <div class="text-on-surface font-medium">{option.label}</div>
                            <div class="text-on-surface-muted mt-1 text-xs">
                                {option.description}
                            </div>
                        </div>
                    </button>
                {/each}
            </Overridable>
        </section>

        <!-- Details: what this task is called. -->
        <section class="space-y-4">
            <h3
                data-rw-heading
                class="text-on-surface-muted flex items-center gap-2 font-mono text-xs font-medium tracking-[0.14em] uppercase"
            >
                <FileText size={16} /> Details
            </h3>
            <Card padding="none">
                <div class="space-y-6 p-6">
                    <div class="grid grid-cols-1 gap-6 sm:grid-cols-2">
                        <Input
                            label="Name"
                            bind:value={name}
                            placeholder="e.g. nightly-backup"
                            disabled={fromToml || adding}
                            hint={fromToml
                                ? "Set in the runner's runwisp.toml. Rename it there; the task keeps its runs."
                                : adding
                                  ? "The same name on each runner makes it one task."
                                  : renameHint}
                        />
                        <Overridable field="group">
                            <Input
                                label="Group"
                                bind:value={group}
                                placeholder="(none)"
                                hint="Optional label for grouping tasks in lists."
                            />
                        </Overridable>
                    </div>
                    <Overridable field="description">
                        <Textarea
                            label="Description"
                            bind:value={description}
                            placeholder="What does this task do?"
                            rows={2}
                            hint="Shown under the name in lists and on the task page."
                        />
                    </Overridable>

                    <!-- Where it runs: which runner, and whether a run goes to one
                         or all its daemons. Part of the same card, not one of its own. -->
                    {#if editableRunner && runnerOptions.length === 0 && !runnerQuery}
                        <p class="text-on-surface-muted text-sm">
                            No runners yet. A task needs a runner to execute on.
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
                                    <SearchInput
                                        bind:value={runnerQuery}
                                        placeholder="Search runners"
                                    />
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
                            {#if !hasBlockedRunner}
                                <p class="text-on-surface-muted mt-1.5 text-xs">
                                    The task is created on each runner you pick.
                                </p>
                            {/if}
                        </fieldset>
                        {#if hasBlockedRunner}
                            <p class="text-on-surface-muted mt-1.5 text-xs">
                                Greyed-out runners don't accept tasks from Station. To allow it,
                                restart the runner's daemon with
                                <code class="font-mono">RUNWISP_ALLOW=station-defaults</code>.
                            </p>
                        {/if}
                    {:else}
                        <p class="text-on-surface-muted flex items-center gap-2 text-sm">
                            <Server size={15} class="text-on-surface-faint" />
                            Runs on
                            <span class="text-on-surface font-mono"
                                >{copyScope ? copyScope.selected.join(", ") : runnerId}</span
                            >
                        </p>
                    {/if}

                    {#if !isService}
                        <Overridable field="distribution">
                            <div class="space-y-3">
                                <div
                                    class="text-on-surface-muted flex items-center gap-2 font-mono text-xs font-medium"
                                >
                                    <ArrowLeftRight size={13} /> Distribution
                                </div>
                                <div class="grid grid-cols-1 gap-4 md:grid-cols-2">
                                    {#each distributions as option (option.value)}
                                        {@const Icon = option.icon}
                                        {@const active = distribution === option.value}
                                        <button
                                            type="button"
                                            class={[
                                                "hover:border-primary relative flex flex-col gap-2 rounded-[3px] border p-4 text-left",
                                                active
                                                    ? "bevel-primary border-transparent"
                                                    : "border-outline bg-surface-raised",
                                            ]}
                                            onclick={() => (distribution = option.value)}
                                        >
                                            <div
                                                class={[
                                                    "text-primary flex h-8 w-8 items-center justify-center rounded-full",
                                                    active
                                                        ? "bg-surface-raised"
                                                        : "bg-surface-sunken",
                                                ]}
                                            >
                                                <Icon size={18} />
                                            </div>
                                            <div>
                                                <div class="text-on-surface font-medium">
                                                    {option.label}
                                                </div>
                                                <div class="text-on-surface-muted mt-1 text-xs">
                                                    {option.description}
                                                </div>
                                            </div>
                                        </button>
                                    {/each}
                                </div>
                            </div>
                        </Overridable>
                    {/if}
                </div>
            </Card>
        </section>
    </fieldset>

    <!-- Script: the work itself, the centrepiece of the definition. -->
    <section class="space-y-4">
        <h3
            data-rw-heading
            class="text-on-surface-muted flex items-center gap-2 font-mono text-xs font-medium tracking-[0.14em] uppercase"
        >
            <Terminal size={16} /> Script
        </h3>
        <Overridable field="script">
            <!-- No script: the task runs its TOML's command. -->
            {#if fromToml && !script}
                <TomlScript
                    runnerId={runnerId ?? ""}
                    resolved={resolvedScript}
                    {readonly}
                    onOverride={(execution) => (script = JSON.stringify(execution, null, 2))}
                />
            {:else}
                {#if fromToml}
                    <div
                        class="text-warning-soft-text bevel-warning-soft-text flex flex-wrap items-center justify-between gap-3 rounded-[3px] border border-transparent px-4 py-2.5 text-sm"
                    >
                        <span class="flex items-center gap-2">
                            <Pin size={14} class="shrink-0" />
                            {scriptSaved
                                ? "Overrides the command in runwisp.toml."
                                : "Overrides the command in runwisp.toml once you save."}
                        </span>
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
                    </div>
                {/if}
                <TaskScriptEditor
                    bind:value={script}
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
