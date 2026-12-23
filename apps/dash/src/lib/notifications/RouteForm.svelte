<script lang="ts">
    import { untrack } from "svelte";
    import { X } from "@lucide/svelte";
    import { Button, Checkbox, FormField, Modal, Radio, RadioGroup, Select } from "@runwisp/ui";
    import { apiClient } from "#lib/api/client.js";
    import { toastError, unwrap } from "#lib/api/errors.js";
    import { listTaskRunners } from "#lib/api/runners.js";
    import {
        createRoute,
        updateRoute,
        type NotifierDTO,
        type RouteDTO,
        type RouteInput,
    } from "#lib/api/notifications.js";
    import {
        channelName,
        FAILURE_KINDS,
        isFailureKinds,
        NOTIFICATION_KINDS,
        SEVERITIES,
    } from "#lib/notifications/catalog.js";
    import { parseTaskGlobs, taskNameGlob, typedGlob } from "#lib/notifications/task-glob.js";

    interface Props {
        open: boolean;
        orgId: string;
        route?: RouteDTO | null;
        notifiers: NotifierDTO[];
        /** A new rule's runners and tasks, as a task's or runner's page fills them. */
        preset?: { runnerIds?: string[]; taskGlob?: string };
        onSaved: () => void;
    }

    let { open = $bindable(), orgId, route = null, notifiers, preset, onSaved }: Props = $props();

    let isEdit = $derived(!!route);

    // What the rule is about: the two common choices, or a list of events.
    type About = "failures" | "everything" | "events";
    let about = $state<About | string>("failures");
    let kinds = $state<string[]>([]);
    let minSeverity = $state<RouteInput["minSeverity"]>("");
    let runnerScope = $state<"all" | "some" | string>("all");
    let pickedRunners = $state<string[]>([]);
    const runnerIds = $derived(runnerScope === "all" ? [] : pickedRunners);
    // Task names and patterns (backup-*); none is every task.
    let taskGlobs = $state<string[]>([]);
    let notifierIds = $state<string[]>([]);
    let saving = $state(false);
    // Set by a submit; the errors show from then on and clear once fixed.
    let tried = $state(false);
    const channelError = $derived(
        tried && notifierIds.length === 0 ? "Pick at least one channel." : undefined,
    );
    const eventError = $derived(
        tried && about === "events" && kinds.length === 0 ? "Pick at least one event." : undefined,
    );
    const runnerError = $derived(
        tried && runnerScope === "some" && pickedRunners.length === 0
            ? "Pick at least one runner."
            : undefined,
    );

    // ponytail: the first 20 runners; a search picker when orgs outgrow that.
    let runners = $state<string[]>([]);
    const runnerChoices = $derived([...new Set([...runners, ...pickedRunners])]);

    // The task picker searches on the station, on the picked runners; what is
    // typed is offered as a pattern too. A pick joins the list, and the picker
    // is empty again.
    let pickedTask = $state("");
    let typed = $state("");
    let taskNames = $state<string[]>([]);
    const taskOptions = $derived(
        [...new Set([...taskNames.map(taskNameGlob), typedGlob(typed)])]
            .filter((g) => g && !taskGlobs.includes(g))
            .map((g) => ({ value: g, label: g })),
    );
    let taskSeq = 0;
    async function searchTasks(q: string) {
        const mine = ++taskSeq;
        const on = runnerIds;
        typed = q;
        try {
            const { tasks } = unwrap(
                await apiClient.GET("/api/v1/orgs/{orgId}/tasks", {
                    params: {
                        path: { orgId },
                        query: {
                            q: q.trim() || undefined,
                            runnerId: on.length === 1 ? on[0] : undefined,
                            sort: "name",
                            limit: 100,
                        },
                    },
                }),
            );
            if (mine !== taskSeq) return;
            taskNames = tasks
                .filter((t) => on.length === 0 || on.includes(t.runnerId))
                .map((t) => t.name);
        } catch (err) {
            if (mine === taskSeq) toastError(err, "Couldn't search the tasks.");
        }
    }
    function addTask() {
        taskGlobs = parseTaskGlobs([...taskGlobs, pickedTask].join(","));
        pickedTask = "";
    }

    $effect(() => {
        if (!open) return;
        untrack(() => {
            tried = false;
            listTaskRunners(orgId)
                .then((rs) => (runners = rs.map((r) => r.id)))
                .catch(() => {});
            if (route) {
                const k = route.kinds ?? [];
                about = k.length === 0 ? "everything" : isFailureKinds(k) ? "failures" : "events";
                kinds = [...k];
                minSeverity = (route.minSeverity ?? "") as RouteInput["minSeverity"];
                pickedRunners = [...(route.runnerIds ?? [])];
                taskGlobs = parseTaskGlobs(route.taskGlob ?? "");
                notifierIds = [...(route.notifierIds ?? [])];
            } else {
                about = "failures";
                kinds = [];
                minSeverity = "";
                pickedRunners = [...(preset?.runnerIds ?? [])];
                taskGlobs = parseTaskGlobs(preset?.taskGlob ?? "");
                // With a single channel there is nothing to choose.
                notifierIds = notifiers.length === 1 ? [notifiers[0].id] : [];
            }
            runnerScope = pickedRunners.length > 0 ? "some" : "all";
        });
    });

    function toggle(list: string[], value: string, on: boolean): string[] {
        return on ? [...new Set([...list, value])] : list.filter((v) => v !== value);
    }

    async function save(e: SubmitEvent) {
        e.preventDefault();
        tried = true;
        if (channelError || eventError || runnerError) return;
        const input: RouteInput = {
            enabled: route?.enabled ?? true,
            kinds: about === "failures" ? FAILURE_KINDS : about === "everything" ? [] : kinds,
            minSeverity: about === "events" ? minSeverity : "",
            taskGlob: taskGlobs.join(", "),
            runnerIds,
            notifierIds,
        };
        saving = true;
        try {
            if (route) await updateRoute(orgId, route.id, input);
            else await createRoute(orgId, input);
            open = false;
            onSaved();
        } catch (err) {
            toastError(err, "Couldn't save the rule.");
        } finally {
            saving = false;
        }
    }
</script>

<Modal bind:open title={isEdit ? "Edit rule" : "New rule"} size="lg">
    <!-- A form, so Enter saves; the footer's Save button submits it through form=. -->
    <form id="route-form" class="space-y-5" onsubmit={save}>
        <RadioGroup name="route-about" label="Notify about" bind:value={about}>
            <Radio
                value="failures"
                label="Failures"
                description="Failed runs and services, offline runners, and their recoveries."
            />
            <Radio
                value="everything"
                label="Everything"
                description="Every event except a run starting."
            />
            <Radio value="events" label="Specific events" />
        </RadioGroup>

        {#if about === "events"}
            <div class="space-y-4 border-l-2 border-outline-faint pl-4">
                <FormField error={eventError}>
                    <div class="grid grid-cols-1 gap-2 sm:grid-cols-2">
                        {#each NOTIFICATION_KINDS as k (k.value)}
                            <Checkbox
                                checked={kinds.includes(k.value)}
                                label={k.label}
                                onchange={(e) =>
                                    (kinds = toggle(
                                        kinds,
                                        k.value,
                                        (e.target as HTMLInputElement).checked,
                                    ))}
                            />
                        {/each}
                    </div>
                </FormField>
                <FormField label="Severity">
                    <Select
                        value={minSeverity}
                        options={SEVERITIES}
                        onchange={(v) => (minSeverity = v as RouteInput["minSeverity"])}
                    />
                </FormField>
            </div>
        {/if}

        <RadioGroup name="route-runners" label="Runners" bind:value={runnerScope}>
            <Radio value="all" label="All runners" />
            <Radio value="some" label="Specific runners" />
        </RadioGroup>

        {#if runnerScope === "some"}
            <div class="border-l-2 border-outline-faint pl-4">
                <FormField error={runnerError}>
                    <div class="grid grid-cols-1 gap-2 sm:grid-cols-2">
                        {#each runnerChoices as id (id)}
                            <Checkbox
                                checked={pickedRunners.includes(id)}
                                label={id}
                                onchange={(e) =>
                                    (pickedRunners = toggle(
                                        pickedRunners,
                                        id,
                                        (e.target as HTMLInputElement).checked,
                                    ))}
                            />
                        {/each}
                    </div>
                </FormField>
            </div>
        {/if}

        <FormField label="Tasks" id="route-tasks">
            {#if taskGlobs.length > 0}
                <div class="flex flex-wrap gap-2">
                    {#each taskGlobs as g (g)}
                        <button
                            type="button"
                            class="inline-flex max-w-full items-center gap-1.5 rounded-[3px] px-3 py-2 font-mono text-sm text-primary bevel-primary"
                            aria-label="Remove {g}"
                            onclick={() => (taskGlobs = taskGlobs.filter((x) => x !== g))}
                        >
                            <span class="truncate">{g}</span>
                            <X size={14} class="shrink-0" />
                        </button>
                    {/each}
                </div>
            {/if}
            <Select
                id="route-tasks"
                bind:value={pickedTask}
                options={taskOptions}
                searchable
                onsearch={searchTasks}
                onchange={addTask}
                placeholder={taskGlobs.length > 0 ? "Add a task" : "All tasks"}
            />
        </FormField>

        <FormField label="Send to" required error={channelError}>
            {#if notifiers.length === 0}
                <p class="text-sm text-on-surface-muted">
                    No channels yet. <a
                        href="/settings/notifications?tab=channels"
                        class="text-primary hover:underline"
                        onclick={() => (open = false)}>Add a channel</a
                    > first.
                </p>
            {:else}
                <div class="space-y-2">
                    {#each notifiers as n (n.id)}
                        <Checkbox
                            checked={notifierIds.includes(n.id)}
                            label={channelName(n)}
                            onchange={(e) =>
                                (notifierIds = toggle(
                                    notifierIds,
                                    n.id,
                                    (e.target as HTMLInputElement).checked,
                                ))}
                        />
                    {/each}
                </div>
            {/if}
        </FormField>
    </form>

    {#snippet footer()}
        <div class="flex justify-end gap-2">
            <Button
                type="button"
                variant="secondary"
                onclick={() => (open = false)}
                disabled={saving}>Cancel</Button
            >
            <Button
                type="submit"
                form="route-form"
                variant="primary"
                loading={saving}
                disabled={notifiers.length === 0}
                title={notifiers.length === 0 ? "Add a channel first" : undefined}
            >
                {isEdit ? "Save changes" : "Create rule"}
            </Button>
        </div>
    {/snippet}
</Modal>
