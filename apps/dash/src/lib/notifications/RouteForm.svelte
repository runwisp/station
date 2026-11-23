<script lang="ts">
    import { untrack } from "svelte";
    import { Button, Checkbox, FormField, Input, Modal, Select } from "@runwisp/ui";
    import { toast } from "@runwisp/ui/utils/toast.svelte.js";
    import { toastError } from "#lib/api/errors.js";
    import {
        channelLabel,
        createRoute,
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

    let enabled = $state(true);
    let kinds = $state<string[]>([]);
    let minSeverity = $state<"" | "info" | "warn" | "error">("");
    let taskGlob = $state("");
    let notifierIds = $state<string[]>([]);
    let saving = $state(false);

    $effect(() => {
        if (!open) return;
        if (route) {
            enabled = route.enabled;
            kinds = [...(route.kinds ?? [])];
            minSeverity = (route.minSeverity as "" | "info" | "warn" | "error") ?? "";
            taskGlob = route.taskGlob ?? "";
            notifierIds = [...(route.notifierIds ?? [])];
        } else {
            enabled = true;
            kinds = [];
            minSeverity = "";
            taskGlob = "";
            // With a single channel there is nothing to choose.
            notifierIds = untrack(() => (notifiers.length === 1 ? [notifiers[0].id] : []));
        }
    });

    function toggleKind(kind: string, on: boolean) {
        kinds = on ? [...new Set([...kinds, kind])] : kinds.filter((k) => k !== kind);
    }

    function toggleNotifier(id: string, on: boolean) {
        notifierIds = on ? [...new Set([...notifierIds, id])] : notifierIds.filter((n) => n !== id);
    }

    async function save(e: SubmitEvent) {
        e.preventDefault();
        if (notifierIds.length === 0) {
            toast.warning("Select at least one channel to notify.");
            return;
        }
        const input: RouteInput = {
            enabled,
            kinds,
            minSeverity,
            taskGlob: taskGlob.trim(),
            notifierIds,
        };
        saving = true;
        try {
            if (route) {
                await updateRoute(orgId, route.id, input);
            } else {
                await createRoute(orgId, input);
            }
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
    <form id="route-form" class="space-y-4" onsubmit={save}>
        <FormField
            label="Event kinds"
            hint="Leave all unchecked to match every kind except Run started, which must be checked explicitly."
        >
            <div class="grid grid-cols-1 gap-2 sm:grid-cols-2">
                {#each NOTIFICATION_KINDS as k (k.value)}
                    <Checkbox
                        checked={kinds.includes(k.value)}
                        label={k.label}
                        onchange={(e) =>
                            toggleKind(k.value, (e.target as HTMLInputElement).checked)}
                    />
                {/each}
            </div>
        </FormField>

        <FormField label="Minimum severity">
            <Select
                value={minSeverity}
                options={SEVERITIES}
                onchange={(v) => (minSeverity = v as "" | "info" | "warn" | "error")}
            />
        </FormField>

        <FormField
            label="Task name pattern"
            hint="Matches the task name only, not the runner, for example web-* for every task starting with web-. Runner events skip this pattern. Leave empty for all tasks."
            id="route-task-glob"
        >
            <Input id="route-task-glob" bind:value={taskGlob} placeholder="*" />
        </FormField>

        <FormField label="Notify channels" required>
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
                            label={`${n.displayName} (${channelLabel(n.type)})`}
                            onchange={(e) =>
                                toggleNotifier(n.id, (e.target as HTMLInputElement).checked)}
                        />
                    {/each}
                </div>
            {/if}
        </FormField>

        <Checkbox bind:checked={enabled} label="Enabled" />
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
