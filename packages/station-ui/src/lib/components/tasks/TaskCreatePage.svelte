<script lang="ts">
    import { onMount, untrack } from "svelte";
    import { AlertDialog, Button, PageContainer } from "@runwisp/ui";
    import { UnsavedEditController } from "../../utils/unsaved-edit-controller.svelte.js";
    import EntityDetailHeader from "../EntityDetailHeader.svelte";

    import TaskDefinition from "./TaskDefinition.svelte";
    import {
        EXECUTION_DEFAULTS,
        containerRefusal,
        parseExecution,
        scriptProblem,
    } from "./task-script-schema.js";
    import TaskRuntime from "./TaskRuntime.svelte";
    import TaskScheduling from "./TaskScheduling.svelte";

    import { ListTodo, ChevronRight, Info } from "@lucide/svelte";
    import type {
        Task,
        TaskRunner,
        TaskSchedule,
        TaskDistribution,
        ConcurrencyBehavior,
        RestartPolicy,
        LogOnFull,
        LogStorage,
        CatchUpPolicy,
        TaskKind,
        ServiceRestartBackoff,
    } from "./types.js";
    import { toast } from "@runwisp/ui/utils/toast.svelte.js";

    let {
        runners,
        onSearchRunners,
        schedules = $bindable([]),
        from,
        runnerId,
        takenRunners = [],
        onCreate,
    } = $props<{
        /** The runners to pick from: the first page, or the latest search's. */
        runners: TaskRunner[];
        /** Searches the runners; the host answers by replacing runners. */
        onSearchRunners?: (query: string) => unknown;
        schedules?: TaskSchedule[];
        /** Duplicate: the task to fill the form from (its schedules come through schedules). */
        from?: Task;
        /** The runner to start on (New task from a runner); it must be in runners. */
        runnerId?: string;
        /**
         * Add to runner: from goes on more runners. These have it already;
         * its name is locked, as the name makes it one task.
         */
        takenRunners?: string[];
        /** Reports its own failure (and rejects); the page reports success. */
        onCreate: (
            task: Omit<
                Task,
                | "id"
                | "runnerId"
                | "enabled"
                | "lastRunAt"
                | "lastRunStatus"
                | "nextRunAt"
                | "scheduleSummary"
            > & {
                /** One task is created on each. */
                runnerIds: string[];
                taskSchedules: TaskSchedule[];
            },
        ) => Promise<string[] | void>;
    }>();

    let isSaving = $state(false);
    // What the station refused the last create with (a 409: a runner that
    // can't run the script, a name taken there), until the form changes.
    let refused = $state<{ message: string; for: string } | null>(null);

    // Read once: the form is the user's from here on.
    const src: Task | undefined = untrack(() => from);
    let name = $state(src?.name ?? "");
    let group = $state(src?.group ?? "");
    let description = $state(src?.description ?? "");
    // Start on the runner asked for. Otherwise preselect one that can take the
    // task now: online with containers (the recommended way to run a script),
    // then online, then any that accepts Station tasks. A duplicate leaves the
    // pick to the user.
    const usable = untrack(() => runners.filter((r: TaskRunner) => r.stationDispatch !== false));
    const asked = untrack(() => runners.find((r: TaskRunner) => r.id === runnerId));
    const online = usable.filter((r: TaskRunner) => r.online);
    const preselected =
        asked?.id ??
        (src
            ? undefined
            : (
                  online.find((r: TaskRunner) => r.capabilities?.container?.available) ??
                  online[0] ??
                  usable[0]
              )?.id);
    let runnerIds = $state<string[]>(preselected ? [preselected] : []);
    // Every runner seen, so a picked one stays listed (with its capabilities)
    // after a search that doesn't match it.
    const seen = new Map<string, TaskRunner>();
    const shownRunners = $derived.by(() => {
        for (const r of runners) seen.set(r.id, r);
        const picked = runnerIds
            .filter((id: string) => !runners.some((r: TaskRunner) => r.id === id))
            .flatMap((id: string) => seen.get(id) ?? []);
        return [...picked, ...runners];
    });
    let kind = $state<TaskKind | undefined>(src?.kind ?? "task");
    let script = $state(
        // A runwisp.toml task running its TOML's command copies that command.
        src?.script || src?.resolvedScript || JSON.stringify(EXECUTION_DEFAULTS.container, null, 2),
    );
    let distribution = $state<TaskDistribution>(src?.distribution ?? "load-balanced");
    let concurrencyLimit = $state<number | null>(src ? src.concurrencyLimit : 1);
    let timeout = $state<number | null>(src?.timeout ?? null);
    let concurrencyBehavior = $state<ConcurrencyBehavior>(src?.concurrencyBehavior ?? "queue");
    let maxQueueSize = $state<number | null>(src?.maxQueueSize ?? null);
    // Mirror a daemon task that sets no retry keys: no retries, 5s delay once enabled.
    let restartPolicy = $state<RestartPolicy>(src?.restartPolicy ?? "never");
    let maxRetries = $state<number | null>(src ? src.maxRetries : 3);
    let retryDelay = $state<number | null>(src ? src.retryDelay : 5000);
    let retryBackoff = $state<"linear" | "exponential" | null>(
        src ? src.retryBackoff : "exponential",
    );
    let env = $state<Record<string, string> | undefined>(src?.env);
    let gracefulStop = $state<number | null>(src?.gracefulStop ?? null);
    let logMaxSize = $state<number | null>(src?.logMaxSize ?? null);
    let logOnFull = $state<LogOnFull | undefined>(src?.logOnFull);
    let logStorage = $state<LogStorage>(src?.logStorage ?? "inherit");
    let failures = $state<string[] | null>(src?.failures ?? null);
    let catchUp = $state<CatchUpPolicy | undefined>(src?.catchUp);
    let maxCatchUpRuns = $state<number | null>(src?.maxCatchUpRuns ?? null);
    let jitter = $state<number | null>(src?.jitter ?? null);
    let instances = $state<number | null>(src?.instances ?? null);
    // A daemon service autostarts unless it says otherwise; so does a new one here.
    let autostart = $state(src?.autostart ?? true);
    let restartDelay = $state<number | null>(src?.restartDelay ?? null);
    let restartBackoff = $state<ServiceRestartBackoff | null>(src?.restartBackoff ?? null);
    let backoffResetAfter = $state<number | null>(src?.backoffResetAfter ?? null);
    let retentionInterval = $state<number | null>(src?.retentionInterval ?? null);
    let retentionRuns = $state<number | null>(src?.retentionRuns ?? null);

    const isService = $derived(kind === "service");

    const hasRunner = $derived(runnerIds.length > 0);
    const scriptIssue = $derived(scriptProblem(script));
    // A container script can't go to a runner that can't run one: the create
    // would fail there with the daemon's error, naming no runner.
    const refusal = $derived.by(() => {
        const parsed = parseExecution(script);
        if (!parsed.ok || parsed.data.type !== "container") return "";
        const who = containerRefusal(
            shownRunners.filter((r: TaskRunner) => runnerIds.includes(r.id)),
        );
        return who && `${who}: pick other runners or run the script without a container`;
    });
    const serverRefusal = $derived(
        refused?.for === JSON.stringify([runnerIds, script, name]) ? refused.message : "",
    );
    const isValid = $derived(name.trim() !== "" && hasRunner && !scriptIssue && !refusal);
    // Said next to the title: a disabled button's tooltip never shows on touch.
    const missing = $derived(
        !name.trim() && !hasRunner
            ? "Needs a name and a runner"
            : !name.trim()
              ? "Needs a name"
              : !hasRunner
                ? "Needs a runner"
                : refusal || scriptIssue || "",
    );

    // Leave guard: warn before navigating away from a half-filled form.
    // ponytail: only watches the fields worth losing (name, description,
    // script, schedules), not every runtime knob.
    // The script is compared without what the editor derives on its own (the
    // generated dockerfile), and any type's untouched default counts as
    // blank: on mount the editor may move a blank form to the runner's
    // default (shell when it can't run containers).
    function comparable(text: string): string {
        const parsed = parseExecution(text);
        if (!parsed.ok) return text;
        const { dockerfile: _derived, ...rest } = parsed.data as { dockerfile?: string };
        return JSON.stringify(rest);
    }
    const unedited = new Set(
        untrack(() => [
            comparable(script),
            ...Object.values(EXECUTION_DEFAULTS).map((d) => comparable(JSON.stringify(d))),
        ]),
    );
    const initialSchedules = untrack(() => schedules.length);
    let created = false;
    const isDirty = $derived(
        name.trim() !== (src?.name ?? "") ||
            description.trim() !== (src?.description ?? "").trim() ||
            !unedited.has(comparable(script)) ||
            schedules.length !== initialSchedules,
    );
    const editController = new UnsavedEditController();
    onMount(() =>
        editController.attachNavigationProtection(
            () => !created && editController.shouldBlockNavigation(isDirty),
        ),
    );

    async function handleCreate() {
        if (isSaving || !isValid) return;
        isSaving = true;
        try {
            const failed = await onCreate({
                name,
                group,
                description,
                runnerIds,
                script,
                // The form has no input editor: a new task starts with an empty
                // input, a duplicate with its source's parameters and values.
                defaultInput: src?.defaultInput ?? "{}",
                inputDefinition: src?.inputDefinition,
                distribution,
                concurrencyLimit,
                timeout,
                concurrencyBehavior,
                maxQueueSize,
                restartPolicy,
                maxRetries,
                retryDelay,
                retryBackoff,
                env,
                gracefulStop,
                logMaxSize,
                logOnFull,
                logStorage,
                failures,
                catchUp,
                maxCatchUpRuns,
                jitter,
                kind,
                instances,
                autostart,
                restartDelay,
                restartBackoff,
                backoffResetAfter,
                priority: src?.priority ?? 0,
                retentionInterval,
                retentionRuns,
                // A service can't have schedules; the hidden ones would fail the create.
                taskSchedules: isService ? [] : schedules,
            });
            if (failed?.length) {
                runnerIds = failed;
                return;
            }
            created = true;
            toast.success(
                runnerIds.length > 1 ? `Created on ${runnerIds.length} runners` : "Task created",
            );
        } catch (err) {
            // onCreate toasted it; the form stays as it was. A conflict names
            // what to change, so it also stays by the button until it is.
            const status = (err as { status?: number } | null)?.status;
            if (status === 409 && err instanceof Error && err.message) {
                const message = err.message.charAt(0).toUpperCase() + err.message.slice(1);
                refused = { message, for: JSON.stringify([runnerIds, script, name]) };
            }
        } finally {
            isSaving = false;
        }
    }
</script>

<PageContainer class="space-y-5">
    <EntityDetailHeader
        title={takenRunners.length > 0 ? `Add ${name} to runners` : "New task"}
        breadcrumbItems={[
            { label: "Tasks & Services", href: "/tasks" },
            { label: takenRunners.length > 0 ? "Add to runners" : "New task" },
        ]}
        icon={ListTodo}
        meta={missing ? [{ label: missing, icon: Info }] : []}
    />

    <!-- One page, in the order a task is thought about: what and where
         (Definition), when (Schedule), then the rarely touched knobs folded away. -->
    <TaskDefinition
        bind:name
        bind:group
        bind:description
        bind:runnerIds
        bind:kind
        bind:distribution
        editableRunner
        runners={shownRunners}
        {onSearchRunners}
        {takenRunners}
        bind:script
    />

    {#if !isService}
        <TaskScheduling bind:schedules bind:catchUp bind:maxCatchUpRuns bind:jitter />
    {/if}

    <details class="group max-w-4xl">
        <summary
            class="text-on-surface-muted hover:text-on-surface flex cursor-pointer list-none items-center gap-2 font-mono text-xs font-medium tracking-[0.14em] uppercase"
        >
            <ChevronRight size={16} class="group-open:rotate-90" />
            More settings
            <span class="text-on-surface-faint text-xs font-normal tracking-normal normal-case">
                {isService ? "Instances, restarts" : "Concurrency, retries"}, environment, logs,
                retention
            </span>
        </summary>
        <div class="mt-6">
            <TaskRuntime
                {kind}
                bind:concurrencyLimit
                bind:timeout
                bind:concurrencyBehavior
                bind:maxQueueSize
                bind:restartPolicy
                bind:maxRetries
                bind:retryDelay
                bind:retryBackoff
                bind:env
                bind:gracefulStop
                bind:logMaxSize
                bind:logOnFull
                bind:logStorage
                bind:failures
                bind:instances
                bind:autostart
                bind:restartDelay
                bind:restartBackoff
                bind:backoffResetAfter
                bind:retentionInterval
                bind:retentionRuns
            />
        </div>
    </details>

    <!-- Pinned like the task page's save bar, where the form is filled in: a
         pale disabled button in the top bar went unnoticed. -->
    <div
        class="frost frost-raised shadow-float sticky bottom-4 z-30 flex max-w-4xl flex-wrap items-center justify-end gap-x-4 gap-y-2 rounded-[3px] border px-4 py-3 text-sm"
    >
        {#if serverRefusal}
            <p class="text-warning-soft-text min-w-0 flex-1" role="alert">{serverRefusal}</p>
        {/if}
        <Button
            size="sm"
            variant="primary"
            loading={isSaving}
            disabled={!isValid}
            title={!name.trim()
                ? "Enter a task name first"
                : !hasRunner
                  ? "Pick a runner first"
                  : refusal || scriptIssue || undefined}
            onclick={handleCreate}
        >
            {runnerIds.length > 1 ? `Create on ${runnerIds.length} runners` : "Create task"}
        </Button>
    </div>
</PageContainer>

<AlertDialog
    bind:open={editController.leaveGuardModalOpen}
    title="Leave without creating the task?"
    description="What you've entered so far will be lost."
    confirmLabel="Leave"
    cancelLabel="Stay"
    confirmVariant="danger"
    onConfirm={() => editController.confirmLeaveNavigation()}
    onCancel={() => editController.cancelLeaveNavigation()}
/>
