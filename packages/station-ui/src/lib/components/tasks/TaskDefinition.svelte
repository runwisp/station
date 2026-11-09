<script lang="ts">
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
    import { extractErrorMessage } from "@runwisp/ui/utils/error.js";
    import { alreadyReported } from "@runwisp/station-common";
    import { getTaskOverrides } from "./overrides.js";
    import { untrack } from "svelte";
    import TaskScriptEditor from "./TaskScriptEditor.svelte";
    import TomlScript from "./TomlScript.svelte";
    import Overridable from "./Overridable.svelte";
    import type { TaskExecutionType } from "./task-script-schema.js";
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
    }>();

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
            if (!alreadyReported(err)) toast.error(extractErrorMessage(err, "Failed to reset"));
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

    // The selected runners' advertised container support: any one saying no
    // disables the Container tab; all saying yes earn the "recommended" hint.
    const containerCaps: (RunnerCapabilities["container"] | undefined)[] = $derived(
        selectedRunners.map((r: TaskRunner) => r.capabilities?.container),
    );
    const noContainer = $derived(containerCaps.find((c) => c && !c.available));
    const composeCaps: (RunnerCapabilities["compose"] | undefined)[] = $derived(
        selectedRunners.map((r: TaskRunner) => r.capabilities?.compose),
    );
    const noCompose = $derived(composeCaps.find((c) => c && !c.available));
    const availability = $derived({
        ...(noContainer
            ? {
                  container: {
                      disabled: true,
                      reason: noContainer.reason || "This runner can't run containers.",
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
                description:
                    r.stationDispatch === false
                        ? "Station dispatch is off: only runs tasks from its runwisp.toml"
                        : [
                              r.online === true ? "Online" : r.online === false ? "Offline" : "",
                              r.taskNames
                                  ? `${r.taskNames.length} task${r.taskNames.length !== 1 ? "s" : ""}`
                                  : "",
                          ]
                              .filter(Boolean)
                              .join(" · ") || undefined,
                disabled: r.stationDispatch === false,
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

