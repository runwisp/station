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

