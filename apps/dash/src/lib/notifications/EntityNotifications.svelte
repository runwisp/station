<!--
  A task's or runner's Notifications tab: an on/off switch, the rules that
  send its events (with one to add for it), and its notifications.
-->
<script lang="ts">
    import { Plus } from "@lucide/svelte";
    import { Button, Card, Link, Toggle } from "@runwisp/ui";
    import { toastError } from "#lib/api/errors.js";
    import {
        isMuted,
        listNotifiers,
        listRoutes,
        setMuted,
        type MuteKind,
        type NotifierDTO,
        type RouteDTO,
    } from "#lib/api/notifications.js";
    import InboxTab from "./InboxTab.svelte";
    import RouteForm from "./RouteForm.svelte";
    import RuleSentence from "./RuleSentence.svelte";
    import { matchesTaskGlob } from "./task-glob.js";

    interface Props {
        orgId: string;
        kind: MuteKind;
        /** The task's or runner's ID. */
        id: string;
        /** "task", "service" or "runner", for the copy. */
        noun: string;
        /** A task's runner and name, which rules match on. */
        task?: { runnerId: string; name: string };
        /** May switch it off and add rules (notifications.manage.rules). */
        canManage: boolean;
    }

    let { orgId, kind, id, noun, task, canManage }: Props = $props();

    let muted = $state(false);
    // A task is also silent while its runner is switched off.
    let runnerMuted = $state(false);
    let routes = $state<RouteDTO[]>([]);
    let notifiers = $state<NotifierDTO[]>([]);
    let loaded = $state(false);
    let formOpen = $state(false);

    // ponytail: the first 200 rules and channels, the most an org may have.
    async function load() {
        try {
            const [m, rm, r, n] = await Promise.all([
                isMuted(orgId, kind, id),
                task ? isMuted(orgId, "runner", task.runnerId) : false,
                listRoutes(orgId, { limit: 200 }),
                listNotifiers(orgId, { limit: 200 }),
            ]);
            muted = m;
            runnerMuted = rm;
            routes = r.routes ?? [];
            notifiers = n.notifiers ?? [];
            loaded = true;
        } catch (err) {
            toastError(err, "Couldn't load the notification settings.");
        }
    }

    $effect(() => {
        void [orgId, kind, id];
        void load();
    });

    // The enabled rules that can fire for it. A runner's are those for it or
    // every runner; a task's must also match its name and be about tasks.
    const applying = $derived(
        routes.filter((r) => {
            if (!r.enabled) return false;
            const runnerId = task ? task.runnerId : id;
            if (r.runnerIds?.length && !r.runnerIds.includes(runnerId)) return false;
            if (!task) return true;
            const kinds = r.kinds ?? [];
            const aboutTasks = kinds.length === 0 || kinds.some((k) => !k.startsWith("runner."));
            return aboutTasks && matchesTaskGlob(r.taskGlob ?? "", task.name);
        }),
    );

    // The switch shows the change at once and flips back if the save fails.
    async function setOn(on: boolean) {
        muted = !on;
        try {
            await setMuted(orgId, kind, id, !on);
        } catch (err) {
            muted = on;
            toastError(err, "Couldn't change the notifications.");
        }
    }
</script>

<div class="space-y-5">
    <Card>
        <div class="flex items-center justify-between gap-4">
            <div class="min-w-0">
                <p class="text-sm text-on-surface">
                    {#if muted}
                        Off: nothing about this {noun} is sent or added to the inbox.
                    {:else if runnerMuted && task}
                        Off for its whole runner:
                        <Link href="/runners/{task.runnerId}?tab=notifications"
                            >{task.runnerId}</Link
                        >
                        has notifications switched off.
                    {:else if !loaded}
                        &nbsp;
                    {:else if applying.length === 0}
                        No rule covers this {noun}, so its events go nowhere.
                    {:else}
                        On: {applying.length === 1 ? "this rule sends" : "these rules send"} its events.
                    {/if}
                </p>
            </div>
            {#if canManage}
                <Toggle
                    checked={!muted && !runnerMuted}
                    disabled={!loaded || runnerMuted}
                    label="Notifications for this {noun}"
                    class="shrink-0 [&>div]:sr-only"
                    onchange={setOn}
                />
            {/if}
        </div>

        {#if loaded && !muted && !runnerMuted}
            {#if applying.length > 0}
                <ul class="mt-4 space-y-2">
                    {#each applying as r (r.id)}
                        <li
                            class="rounded-[3px] bg-surface-sunken px-3 py-2 text-sm text-on-surface-muted"
                        >
                            <RuleSentence route={r} {notifiers} />
                        </li>
                    {/each}
                </ul>
            {/if}
            <div class="mt-4 flex flex-wrap items-center gap-4">
                {#if canManage}
                    <Button variant="secondary" size="sm" onclick={() => (formOpen = true)}>
                        {#snippet icon()}<Plus size={14} />{/snippet}
                        Add rule for this {noun}
                    </Button>
                {/if}
                <Link href="/settings/notifications" variant="muted" class="text-sm">All rules</Link
                >
            </div>
        {/if}
    </Card>

    <InboxTab {orgId} {canManage} filter={task ? { taskId: [id] } : { runnerId: id }} />
</div>

<RouteForm
    bind:open={formOpen}
    {orgId}
    {notifiers}
    preset={task ? { runnerIds: [task.runnerId], taskGlob: task.name } : { runnerIds: [id] }}
    onSaved={load}
/>
