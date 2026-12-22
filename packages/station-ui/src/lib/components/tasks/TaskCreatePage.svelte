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
    import type { TaskEditFields } from "./task-detail-state.js";
    import type { NewTask, Task, TaskRunner, TaskSchedule, SecretRef } from "./types.js";
    import { variableNames } from "./env-rows.js";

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
        onCreate: (task: NewTask) => Promise<string[] | void>;
    }>();

    let isSaving = $state(false);

    // Read once: the form is the user's from here on.
    const src: Task | undefined = untrack(() => from);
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
    // A source's null is a choice (no limit); only a new task gets the defaults.
    let form = $state<TaskEditFields>({
        name: src?.name ?? "",
        group: src?.group ?? "",
        description: src?.description ?? "",
        kind: src?.kind ?? "task",
        // A runwisp.toml task running its TOML's command copies that command.
        script:
            src?.script ||
            src?.resolvedScript ||
            JSON.stringify(EXECUTION_DEFAULTS.container, null, 2),
        distribution: src?.distribution ?? "load-balanced",
        concurrencyLimit: src ? src.concurrencyLimit : 1,
        timeout: src?.timeout ?? null,
        concurrencyBehavior: src?.concurrencyBehavior ?? "queue",
        maxQueueSize: src?.maxQueueSize ?? null,
        // Mirror a daemon task that sets no retry keys: no retries, 5s delay once enabled.
        restartPolicy: src?.restartPolicy ?? "never",
        maxRetries: src ? src.maxRetries : 3,
        retryDelay: src ? src.retryDelay : 5000,
        retryBackoff: src ? src.retryBackoff : "exponential",
        env: src?.env,
        secretPatch: {},
        gracefulStop: src?.gracefulStop ?? null,
        logMaxSize: src?.logMaxSize ?? null,
        logOnFull: src?.logOnFull,
        logStorage: src?.logStorage ?? "inherit",
        failures: src?.failures ?? null,
        catchUp: src?.catchUp,
        maxCatchUpRuns: src?.maxCatchUpRuns ?? null,
        jitter: src?.jitter ?? null,
        instances: src?.instances ?? null,
        // A daemon service autostarts unless it says otherwise; so does a new one here.
        autostart: src?.autostart ?? true,
        restartDelay: src?.restartDelay ?? null,
        restartBackoff: src?.restartBackoff ?? null,
        backoffResetAfter: src?.backoffResetAfter ?? null,
        retentionInterval: src?.retentionInterval ?? null,
        retentionRuns: src?.retentionRuns ?? null,
    });
    // A duplicate copies its source's station secrets (runwisp.toml ones stay
    // on its runner): they show as saved, and a save sends copySecretsFrom.
    const copiedSecrets: SecretRef[] = (src?.secrets ?? []).filter(
        (s: SecretRef) => s.source === "station",
    );

    const isService = $derived(form.kind === "service");

    const hasRunner = $derived(runnerIds.length > 0);
    // The script editor says why either blocks Create; here they only gate it.
    const scriptIssue = $derived(scriptProblem(form.script));
    const refusal = $derived.by(() => {
        const parsed = parseExecution(form.script);
        if (!parsed.ok || parsed.data.type !== "container") return "";
        return containerRefusal(shownRunners.filter((r: TaskRunner) => runnerIds.includes(r.id)));
    });
    const isValid = $derived(form.name.trim() !== "" && hasRunner && !scriptIssue && !refusal);
    // Said next to the title: a disabled button's tooltip never shows on touch.
    const missing = $derived(
        !form.name.trim() && !hasRunner
            ? "Needs a name and a runner"
            : !form.name.trim()
              ? "Needs a name"
              : !hasRunner
                ? "Needs a runner"
                : "",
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
            comparable(form.script),
            ...Object.values(EXECUTION_DEFAULTS).map((d) => comparable(JSON.stringify(d))),
        ]),
    );
    const initialSchedules = untrack(() => schedules.length);
    let created = false;
    const isDirty = $derived(
        form.name.trim() !== (src?.name ?? "") ||
            (form.description ?? "").trim() !== (src?.description ?? "").trim() ||
            !unedited.has(comparable(form.script)) ||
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
                ...form,
                runnerIds,
                // The form has no input editor: a new task starts with an empty
                // input, a duplicate with its source's parameters and values.
                defaultInput: src?.defaultInput ?? "{}",
                inputDefinition: src?.inputDefinition,
                copySecretsFrom: copiedSecrets.length ? src?.id : undefined,
                priority: src?.priority ?? 0,
                // A service can't have schedules; the hidden ones would fail the create.
                taskSchedules: isService ? [] : schedules,
            });
            if (failed?.length) {
                runnerIds = failed;
                return;
            }
            // No toast: onCreate opens the new task.
            created = true;
        } catch {
            // onCreate toasted it; the form stays as it was.
        } finally {
            isSaving = false;
        }
    }
</script>

<PageContainer class="space-y-5">
    <EntityDetailHeader
        title={takenRunners.length > 0 ? `Add ${form.name} to runners` : "New task"}
        breadcrumbItems={[
            { label: "Tasks & services", href: "/tasks" },
            { label: takenRunners.length > 0 ? "Add to runners" : "New task" },
        ]}
        icon={ListTodo}
        meta={missing ? [{ label: missing, icon: Info }] : []}
    />

    <!-- One page, in the order a task is thought about: what and where
         (Definition), when (Schedule), then the rarely touched knobs folded away. -->
    <TaskDefinition
        bind:name={form.name}
        bind:group={form.group}
        bind:description={form.description}
        bind:runnerIds
        bind:kind={form.kind}
        bind:distribution={form.distribution}
        editableRunner
        runners={shownRunners}
        {onSearchRunners}
        {takenRunners}
        bind:script={form.script}
        variableNames={variableNames(form.env, copiedSecrets, form.secretPatch)}
    />

    {#if !isService}
        <TaskScheduling
            bind:schedules
            bind:catchUp={form.catchUp}
            bind:maxCatchUpRuns={form.maxCatchUpRuns}
            bind:jitter={form.jitter}
        />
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
                kind={form.kind}
                bind:concurrencyLimit={form.concurrencyLimit}
                bind:timeout={form.timeout}
                bind:concurrencyBehavior={form.concurrencyBehavior}
                bind:maxQueueSize={form.maxQueueSize}
                bind:restartPolicy={form.restartPolicy}
                bind:maxRetries={form.maxRetries}
                bind:retryDelay={form.retryDelay}
                bind:retryBackoff={form.retryBackoff}
                bind:env={form.env}
                secrets={copiedSecrets}
                bind:secretPatch={form.secretPatch}
                bind:gracefulStop={form.gracefulStop}
                bind:logMaxSize={form.logMaxSize}
                bind:logOnFull={form.logOnFull}
                bind:logStorage={form.logStorage}
                bind:failures={form.failures}
                bind:instances={form.instances}
                bind:autostart={form.autostart}
                bind:restartDelay={form.restartDelay}
                bind:restartBackoff={form.restartBackoff}
                bind:backoffResetAfter={form.backoffResetAfter}
                bind:retentionInterval={form.retentionInterval}
                bind:retentionRuns={form.retentionRuns}
            />
        </div>
    </details>

    <!-- Pinned like the task page's save bar, where the form is filled in: a
         pale disabled button in the top bar went unnoticed. -->
    <div
        class="frost frost-raised shadow-float sticky bottom-4 z-30 flex max-w-4xl flex-wrap items-center justify-end gap-x-4 gap-y-2 rounded-[3px] border px-4 py-3 text-sm"
    >
        <Button
            size="sm"
            variant="primary"
            loading={isSaving}
            disabled={!isValid}
            title={!form.name.trim()
                ? "Enter a task name first"
                : !hasRunner
                  ? "Pick a runner first"
                  : undefined}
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
    onConfirm={() => editController.confirmLeaveNavigation()}
    onCancel={() => editController.cancelLeaveNavigation()}
/>
