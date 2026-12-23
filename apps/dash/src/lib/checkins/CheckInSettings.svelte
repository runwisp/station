<!-- A check-in's Settings tab. Save shows once something differs. -->
<script lang="ts">
    import { onMount, untrack } from "svelte";
    import { AlertDialog, Button, Card, FormField, Link, Select } from "@runwisp/ui";
    import { DurationField, UnsavedEditController } from "@runwisp/station-ui";
    import { formatDurationExact } from "@runwisp/ui/utils/format.js";
    import { toastError } from "#lib/api/errors.js";
    import { patchCheckIn } from "./api.js";
    import type { CheckInDetail } from "./checkins.js";
    import { formValid, fromForm, toForm } from "./schedule.js";
    import ScheduleField from "./ScheduleField.svelte";

    let {
        checkIn,
        orgId,
        canEdit,
        onSaved,
    }: {
        checkIn: CheckInDetail;
        orgId: string;
        canEdit: boolean;
        onSaved: () => Promise<void>;
    } = $props();

    // Seeded from the check-in; a background refresh must not wipe edits.
    const seed = () => ({
        schedule: toForm(checkIn.cron, checkIn.timezone),
        late: checkIn.lateSeconds ? "fixed" : "auto",
        lateMs: ((checkIn.lateSeconds || checkIn.autoLateSeconds || 3600) * 1000) as number | null,
    });
    let form = $state(untrack(seed));
    let saved = $state(untrack(seed));

    const body = (f: typeof form) => ({
        ...fromForm(f.schedule),
        lateSeconds:
            f.late === "auto" || f.schedule.mode === "none"
                ? 0
                : Math.round((f.lateMs ?? 0) / 1000),
    });
    const dirty = $derived(JSON.stringify(body(form)) !== JSON.stringify(body(saved)));
    const lateOk = $derived(
        form.late === "auto" ||
            ((form.lateMs ?? 0) >= 60_000 && (form.lateMs ?? 0) <= 7 * 86_400_000),
    );
    const valid = $derived(formValid(form.schedule) && lateOk);
    // Auto follows the schedule, so an unsaved one makes the figure stale.
    const auto = $derived(
        checkIn.autoLateSeconds && !dirty
            ? `Auto (${formatDurationExact(checkIn.autoLateSeconds * 1000)})`
            : "Auto",
    );

    let saving = $state(false);
    async function save(e?: Event) {
        e?.preventDefault();
        if (!valid) return;
        saving = true;
        try {
            await patchCheckIn(orgId, checkIn.name, body(form));
            await onSaved();
            form = seed();
            saved = seed();
            editController.markSaved();
        } catch (err) {
            toastError(err, "Couldn't save the check-in.");
        } finally {
            saving = false;
        }
    }

    const editController = new UnsavedEditController();
    onMount(() =>
        editController.attachNavigationProtection(() =>
            editController.shouldBlockNavigation(dirty),
        ),
    );
</script>

<svelte:window
    onkeydown={(e) =>
        editController.handleWindowKeydown(e, {
            hasUnsavedChanges: dirty,
            isSaving: saving,
            onSave: save,
        })}
/>

<form class="max-w-4xl" onsubmit={save}>
    <Card padding="lg">
        <div class="space-y-5">
            <ScheduleField bind:form={form.schedule} disabled={!canEdit} />

            {#if form.schedule.mode !== "none"}
                <div class="grid gap-3 sm:grid-cols-2">
                    <Select
                        label="Alert when late by"
                        bind:value={form.late}
                        disabled={!canEdit}
                        options={[
                            { value: "auto", label: auto },
                            { value: "fixed", label: "Set time" },
                        ]}
                    />
                    {#if form.late === "fixed"}
                        <DurationField
                            bind:value={form.lateMs}
                            disabled={!canEdit}
                            label="Allowed delay"
                            units={["minutes", "hours", "days"]}
                            error={lateOk ? undefined : "Enter a time from 1 minute to 7 days"}
                        />
                    {/if}
                </div>
            {/if}

            <FormField label="Notify">
                <Link href="/settings/notifications" variant="primary" class="text-sm"
                    >Notification rules</Link
                >
            </FormField>

            {#if dirty}
                <div class="flex justify-end gap-3">
                    <Button variant="secondary" onclick={() => (form = $state.snapshot(saved))}
                        >Discard</Button
                    >
                    <Button type="submit" variant="primary" loading={saving} disabled={!valid}
                        >Save</Button
                    >
                </div>
            {/if}
        </div>
    </Card>
</form>

<AlertDialog
    bind:open={editController.leaveGuardModalOpen}
    title="Leave with unsaved changes?"
    description="Your edits to this check-in haven't been saved."
    confirmLabel="Leave without saving"
    cancelLabel="Stay"
    onConfirm={() => editController.confirmLeaveNavigation()}
    onCancel={() => editController.cancelLeaveNavigation()}
/>
