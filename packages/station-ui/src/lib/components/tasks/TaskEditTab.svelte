<script lang="ts">
    import TaskDefinition from "./TaskDefinition.svelte";
    import TaskRuntime from "./TaskRuntime.svelte";
    import TaskScheduling from "./TaskScheduling.svelte";
    import TaskTriggers from "./TaskTriggers.svelte";
    import Overridable from "./Overridable.svelte";
    import TaskParamList from "./TaskParamList.svelte";
    import type { TaskEditFields } from "./task-detail-state.js";
    import { getTaskOverrides } from "./overrides.js";
    import { secretCoverage } from "./runner-edits.js";
    import { variableNames } from "./env-rows.js";
    import type { Task, TaskRunner, TaskSchedule, TaskTrigger } from "./types.js";

    // The task detail page's editor tabs: Definition, Scheduling and Settings.
    let {
        tabId,
        form = $bindable(),
        schedules = $bindable(),
        task,
        runners,
        readonly,
        triggers,
        triggerTargets,
        onSearchTriggerTargets,
        onTriggersChange,
        secretsBlockedReason,
    }: {
        tabId: string;
        form: TaskEditFields;
        schedules: TaskSchedule[];
        task: Task;
        runners: TaskRunner[];
        readonly: boolean;
        triggers: TaskTrigger[];
        triggerTargets: { id: string; name: string }[];
        onSearchTriggerTargets?: (query: string) => void;
        /** Omit to hide the trigger editor. */
        onTriggersChange?: (triggers: TaskTrigger[]) => Promise<void>;
        secretsBlockedReason?: string;
    } = $props();

    // Several runners picked: the editor shows every secret any of them has.
    const overrides = getTaskOverrides();
    const covered = $derived.by(() => {
        const scope = overrides?.scope;
        return scope && scope.selected.length > 1
            ? secretCoverage(scope.drafts.secrets, scope.selected)
            : undefined;
    });
    const secrets = $derived(covered?.secrets ?? task.secrets);
</script>

{#if tabId === "definition"}
    <TaskDefinition
        bind:name={form.name}
        bind:group={form.group}
        bind:description={form.description}
        bind:kind={form.kind}
        bind:distribution={form.distribution}
        runnerId={task.runnerId}
        {runners}
        fromToml={task.source === "toml"}
        resolvedScript={task.resolvedScript}
        bind:script={form.script}
        {readonly}
        variableNames={variableNames(form.env, secrets, form.secretPatch)}
    />
    <TaskParamList {task} />
{:else if tabId === "scheduling"}
    <!-- A disabled fieldset locks every control inside for a read-only viewer
         (collapsed sections stay collapsed). -->
    <fieldset disabled={readonly} class="min-w-0">
        <TaskScheduling
            bind:schedules
            bind:catchUp={form.catchUp}
            bind:maxCatchUpRuns={form.maxCatchUpRuns}
            bind:jitter={form.jitter}
        />
    </fieldset>
    {#if onTriggersChange}
        <Overridable field="triggers">
            <TaskTriggers
                {triggers}
                targets={triggerTargets}
                onSearch={onSearchTriggerTargets}
                onChange={onTriggersChange}
            />
        </Overridable>
    {/if}
{:else if tabId === "runtime"}
    <fieldset disabled={readonly} class="min-w-0">
        <TaskRuntime
            bind:form
            {secrets}
            secretCoverage={covered?.coverage}
            {secretsBlockedReason}
            {readonly}
        />
    </fieldset>
{/if}
