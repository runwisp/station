<script lang="ts">
    import { untrack } from "svelte";
    import {
        Button,
        Checkbox,
        FormField,
        Input,
        Modal,
        Radio,
        RadioGroup,
        Select,
    } from "@runwisp/ui";
    import { apiClient } from "#lib/api/client.js";
    import { toastError } from "#lib/api/errors.js";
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
    let runnerIds = $state<string[]>([]);
    let taskGlob = $state("");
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

    // ponytail: the first 20 runners and 200 tasks; a search picker when
    // orgs outgrow that.
    let runners = $state<string[]>([]);
    const runnerChoices = $derived([...new Set([...runners, ...runnerIds])]);
    let tasks = $state<{ name: string; runnerId: string }[]>([]);
    // Task names to complete the last pattern in the list with, from the
    // picked runners; each suggestion keeps the patterns before it.
    const taskSuggestions = $derived.by(() => {
        const head = taskGlob.includes(",")
            ? taskGlob.slice(0, taskGlob.lastIndexOf(",")) + ", "
            : "";
        const names = tasks
            .filter((t) => runnerIds.length === 0 || runnerIds.includes(t.runnerId))
            .map((t) => t.name);
        return [...new Set(names)].sort().map((n) => head + n);
    });

    $effect(() => {
        if (!open) return;
        untrack(() => {
            tried = false;
            listTaskRunners(orgId)
                .then((rs) => (runners = rs.map((r) => r.id)))
                .catch(() => {});
            apiClient
                .GET("/api/v1/orgs/{orgId}/tasks", {
                    params: { path: { orgId }, query: { limit: 200 } },
                })
                .then(({ data }) => (tasks = data?.tasks ?? []))
                .catch(() => {});
            if (route) {
                const k = route.kinds ?? [];
                about = k.length === 0 ? "everything" : isFailureKinds(k) ? "failures" : "events";
                kinds = [...k];
                minSeverity = (route.minSeverity ?? "") as RouteInput["minSeverity"];
                runnerIds = [...(route.runnerIds ?? [])];
                taskGlob = route.taskGlob ?? "";
                notifierIds = [...(route.notifierIds ?? [])];
            } else {
                about = "failures";
                kinds = [];
                minSeverity = "";
                runnerIds = [...(preset?.runnerIds ?? [])];
                taskGlob = preset?.taskGlob ?? "";
                // With a single channel there is nothing to choose.
                notifierIds = notifiers.length === 1 ? [notifiers[0].id] : [];
            }
        });
    });

    function toggle(list: string[], value: string, on: boolean): string[] {
        return on ? [...new Set([...list, value])] : list.filter((v) => v !== value);
    }

    async function save(e: SubmitEvent) {
        e.preventDefault();
        tried = true;
        if (channelError || eventError) return;
        const input: RouteInput = {
            enabled: route?.enabled ?? true,
            kinds: about === "failures" ? FAILURE_KINDS : about === "everything" ? [] : kinds,
            minSeverity: about === "events" ? minSeverity : "",
            taskGlob: taskGlob.trim(),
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

<Modal bind:open title={isEdit ? "Edit rule" : "Add rule"} size="lg">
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

        <FormField label="Runners" hint="None picked is every runner.">
            <div class="flex flex-wrap gap-2">
                {#each runnerChoices as id (id)}
                    {@const on = runnerIds.includes(id)}
                    <button
                        type="button"
                        aria-pressed={on}
                        class="rounded-[3px] border px-2.5 py-1 font-mono text-sm {on
                            ? 'border-primary bg-primary/10 text-primary'
                            : 'border-outline text-on-surface-muted hover:text-on-surface'}"
                        onclick={() => (runnerIds = toggle(runnerIds, id, !on))}>{id}</button
                    >
                {/each}
            </div>
        </FormField>

        <FormField label="Tasks" hint="Comma-separated" id="route-task-glob">
            <Input
                id="route-task-glob"
                bind:value={taskGlob}
                placeholder="All tasks"
                list="route-task-names"
                autocomplete="off"
            />
            <datalist id="route-task-names">
                {#each taskSuggestions as s (s)}<option value={s}></option>{/each}
            </datalist>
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
