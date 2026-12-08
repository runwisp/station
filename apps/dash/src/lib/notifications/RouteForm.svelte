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
    import { toast } from "@runwisp/ui/utils/toast.svelte.js";
    import { toastError } from "#lib/api/errors.js";
    import { listTaskRunners } from "#lib/api/runners.js";
    import {
        channelName,
        createRoute,
        FAILURE_KINDS,
        isFailureKinds,
        NOTIFICATION_KINDS,
        SEVERITIES,
        updateRoute,
        type NotifierDTO,
        type RouteDTO,
        type RouteInput,
    } from "#lib/api/notifications.js";

    interface Props {
        open: boolean;
        orgId: string;
        route?: RouteDTO | null;
        notifiers: NotifierDTO[];
        onSaved: () => void;
    }

    let { open = $bindable(), orgId, route = null, notifiers, onSaved }: Props = $props();

    let isEdit = $derived(!!route);

    // What the rule is about: the two common choices, or a list of events.
    type About = "failures" | "everything" | "events";
    let about = $state<About | string>("failures");
    let kinds = $state<string[]>([]);
    let minSeverity = $state<RouteInput["minSeverity"]>("");
    let runnerId = $state("");
    let taskGlob = $state("");
    let notifierIds = $state<string[]>([]);
    let saving = $state(false);

    // ponytail: the first 20 runners; a search picker when orgs outgrow that.
    let runners = $state<string[]>([]);
    const runnerOptions = $derived([
        { value: "", label: "All runners" },
        ...[...new Set([...runners, ...(runnerId ? [runnerId] : [])])].map((id) => ({
            value: id,
            label: id,
        })),
    ]);

    $effect(() => {
        if (!open) return;
        untrack(() => {
            listTaskRunners(orgId)
                .then((rs) => (runners = rs.map((r) => r.id)))
                .catch(() => {});
            if (route) {
                const k = route.kinds ?? [];
                about = k.length === 0 ? "everything" : isFailureKinds(k) ? "failures" : "events";
                kinds = [...k];
                minSeverity = (route.minSeverity ?? "") as RouteInput["minSeverity"];
                runnerId = route.runnerId ?? "";
                taskGlob = route.taskGlob ?? "";
                notifierIds = [...(route.notifierIds ?? [])];
            } else {
                about = "failures";
                kinds = [];
                minSeverity = "";
                runnerId = "";
                taskGlob = "";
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
        if (notifierIds.length === 0) {
            toast.warning("Pick at least one channel.");
            return;
        }
        if (about === "events" && kinds.length === 0) {
            toast.warning("Pick at least one event.");
            return;
        }
        const input: RouteInput = {
            enabled: route?.enabled ?? true,
            kinds: about === "failures" ? FAILURE_KINDS : about === "everything" ? [] : kinds,
            minSeverity: about === "events" ? minSeverity : "",
            taskGlob: taskGlob.trim(),
            runnerId,
            notifierIds,
        };
        saving = true;
        try {
            if (route) await updateRoute(orgId, route.id, input);
            else await createRoute(orgId, input);
            toast.success(route ? "Rule updated." : "Rule created.");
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
                description="Failed, timed-out, crashed or missed runs, failing services, offline runners."
            />
            <Radio
                value="everything"
                label="Everything"
                description="Every event, successful runs included, except a run starting."
            />
            <Radio value="events" label="Specific events" />
        </RadioGroup>

        {#if about === "events"}
            <div class="space-y-4 border-l-2 border-outline-faint pl-4">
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
                <FormField label="Severity">
                    <Select
                        value={minSeverity}
                        options={SEVERITIES}
                        onchange={(v) => (minSeverity = v as RouteInput["minSeverity"])}
                    />
                </FormField>
            </div>
        {/if}

        <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
            <FormField label="Runner">
                <Select
                    value={runnerId}
                    options={runnerOptions}
                    onchange={(v) => (runnerId = v as string)}
                />
            </FormField>
            <FormField
                label="Tasks"
                hint="A name, or a pattern like web-*. Runner events ignore it."
                id="route-task-glob"
            >
                <Input id="route-task-glob" bind:value={taskGlob} placeholder="All tasks" />
            </FormField>
        </div>

        <FormField label="Send to" required>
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
                disabled={saving || notifiers.length === 0}
                title={notifiers.length === 0 ? "Add a channel first" : undefined}
            >
                {saving ? "Saving…" : isEdit ? "Save changes" : "Create rule"}
            </Button>
        </div>
    {/snippet}
</Modal>
