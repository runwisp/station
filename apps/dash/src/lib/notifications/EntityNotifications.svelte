<!--
  A task's or runner's Notifications tab: an on/off switch, the rules that
  send its events (with one to add for it), and its notifications. A task
  can be its copies on several runners: the switch then covers them all.
-->
<script lang="ts">
    import { Plus } from "@lucide/svelte";
    import { Button, Card, Link, Toggle } from "@runwisp/ui";
    import { toastError } from "#lib/api/errors.js";
    import {
        listMuted,
        listNotifiers,
        listRoutes,
        muteKey,
        setMuted,
        type MuteKind,
        type NotifierDTO,
        type RouteDTO,
    } from "#lib/api/notifications.js";
    import InboxTab from "./InboxTab.svelte";
    import RouteForm from "./RouteForm.svelte";
    import RuleSentence from "./RuleSentence.svelte";
    import { matchesTaskGlob } from "./task-glob.js";

    interface Copy {
        id: string;
        runnerId: string;
    }

    interface Props {
        orgId: string;
        kind: MuteKind;
        /** The runner's ID, or one task copy's (with task). */
        id?: string;
        /** "task", "service" or "runner", for the copy. */
        noun: string;
        /** One task copy's runner and name, which rules match on. */
        task?: { runnerId: string; name: string };
        /** A task's copies on its runners (instead of id and task). */
        copies?: Copy[];
        /** The task's name, with copies. */
        name?: string;
        /** May switch it off and add rules (notifications.manage.rules). */
        canManage: boolean;
    }

    let { orgId, kind, id = "", noun, task, copies, name, canManage }: Props = $props();

    const isTask = $derived(kind === "task");
    const taskCopies = $derived<Copy[]>(
        copies ?? (task && id ? [{ id, runnerId: task.runnerId }] : []),
    );
    const taskName = $derived(name ?? task?.name ?? "");
    const several = $derived(taskCopies.length > 1);
    // A string, so a new but equal copies array doesn't load again.
    const copyKey = $derived(taskCopies.map((c) => c.id).join(","));

    // The tasks and runners switched off, as muteKey(kind, id).
    let mutes = $state(new Set<string>());
    let routes = $state<RouteDTO[]>([]);
    let notifiers = $state<NotifierDTO[]>([]);
    let loaded = $state(false);
    let formOpen = $state(false);

    // ponytail: the first 200 rules and channels, the most an org may have.
    async function load() {
        try {
            const [m, r, n] = await Promise.all([
                listMuted(orgId),
                listRoutes(orgId, { limit: 200 }),
                listNotifiers(orgId, { limit: 200 }),
            ]);
            mutes = m;
            routes = r.routes ?? [];
            notifiers = n.notifiers ?? [];
            loaded = true;
        } catch (err) {
            toastError(err, "Couldn't load the notification settings.");
        }
    }

    $effect(() => {
        void [orgId, kind, id, copyKey];
        void load();
    });

    const taskOff = (c: Copy) => mutes.has(muteKey("task", c.id));
    // A task is also silent while its runner is switched off.
    const runnerOff = (c: Copy) => mutes.has(muteKey("runner", c.runnerId));
    const offCopies = $derived(taskCopies.filter(taskOff));
    const onCopies = $derived(taskCopies.filter((c) => !taskOff(c)));
    const runnerOffCopies = $derived(taskCopies.filter(runnerOff));
    // Every copy off (a runner: itself off).
    const muted = $derived(
        isTask ? taskCopies.length > 0 && onCopies.length === 0 : mutes.has(muteKey("runner", id)),
    );
    // Every copy's runner off.
    const runnerMuted = $derived(
        isTask && taskCopies.length > 0 && runnerOffCopies.length === taskCopies.length,
    );
    // Some copies on, some off.
    const mixed = $derived(offCopies.length > 0 && onCopies.length > 0);
    // Whether anything is still sent: rules and Add rule show then.
    const live = $derived(isTask ? taskCopies.some((c) => !taskOff(c) && !runnerOff(c)) : !muted);

    // "web-1, web-2", or "all 3 runners" when that is every copy.
    function runnerList(cs: Copy[]): string {
        return several && cs.length === taskCopies.length
            ? `all ${cs.length} runners`
            : cs.map((c) => c.runnerId).join(", ");
    }

    // The runners of the given ones an enabled rule fires for. A runner's
    // rules are those for it or every runner; a task's must also match its
    // name and be about tasks.
    function covered(r: RouteDTO): string[] {
        if (!r.enabled) return [];
        const runnerIds = isTask ? taskCopies.map((c) => c.runnerId) : [id];
        if (isTask) {
            const kinds = r.kinds ?? [];
            const aboutTasks = kinds.length === 0 || kinds.some((k) => !k.startsWith("runner."));
            if (!aboutTasks || !matchesTaskGlob(r.taskGlob ?? "", taskName)) return [];
        }
        const only = r.runnerIds ?? [];
        return only.length ? runnerIds.filter((x) => only.includes(x)) : runnerIds;
    }

    const applying = $derived(
        routes.map((route) => ({ route, runners: covered(route) })).filter((a) => a.runners.length),
    );

    // Turns notifications on or off for the given copies (a runner: itself),
    // shown at once; a failed save reloads the real state.
    async function setOn(on: boolean, which: Copy[] = taskCopies) {
        const targets: { kind: MuteKind; id: string }[] = isTask
            ? which.map((c) => ({ kind: "task", id: c.id }))
            : [{ kind: "runner", id }];
        const change = targets.filter((t) => mutes.has(muteKey(t.kind, t.id)) === on);
        const keys = change.map((t) => muteKey(t.kind, t.id));
        mutes = new Set(on ? [...mutes].filter((k) => !keys.includes(k)) : [...mutes, ...keys]);
        try {
            await Promise.all(change.map((t) => setMuted(orgId, t.kind, t.id, !on)));
        } catch (err) {
            toastError(err, "Couldn't change the notifications.");
            void load();
        }
    }
</script>

{#snippet runnerLinks(cs: Copy[])}
    {#each cs as c, i (c.id)}{i > 0 ? ", " : ""}<Link href="/runners/{c.runnerId}?tab=notifications"
            >{c.runnerId}</Link
        >{/each}
{/snippet}

<div class="space-y-5">
    <Card>
        <div class="flex items-center justify-between gap-4">
            <div class="min-w-0">
                <p class="text-sm text-on-surface">
                    {#if muted}
                        Off: nothing about this {noun} is sent or added to the inbox.
                    {:else if runnerMuted}
                        {several ? "Off on every runner:" : "Off for its whole runner:"}
                        {@render runnerLinks(runnerOffCopies)}
                        {several ? "have" : "has"} notifications switched off.
                    {:else if !loaded}
                        &nbsp;
                    {:else if mixed}
                        On for {runnerList(onCopies)}. Off for {runnerList(offCopies)}.
                    {:else if applying.length === 0}
                        No rule covers this {noun}, so its events go nowhere.
                    {:else}
                        On: {applying.length === 1 ? "this rule sends" : "these rules send"} its events.
                    {/if}
                </p>
                {#if loaded && !runnerMuted && runnerOffCopies.length > 0}
                    <p class="mt-1 text-sm text-on-surface-muted">
                        {@render runnerLinks(runnerOffCopies)}
                        {runnerOffCopies.length === 1 ? "has" : "have"} notifications switched off for
                        the whole runner.
                    </p>
                {/if}
            </div>
            {#if canManage}
                <Toggle
                    checked={!muted && !mixed && !runnerMuted}
                    disabled={!loaded || runnerMuted}
                    label="Notifications for this {noun}{several
                        ? ` on ${runnerList(taskCopies)}`
                        : ''}"
                    class="shrink-0 [&>div]:sr-only"
                    onchange={(on) => setOn(on)}
                />
            {/if}
        </div>

        {#if canManage && loaded && mixed}
            <div class="mt-3 flex flex-wrap gap-2">
                <Button variant="secondary" size="sm" onclick={() => setOn(true, offCopies)}>
                    Turn on for {runnerList(offCopies)}
                </Button>
                <Button variant="secondary" size="sm" onclick={() => setOn(false, onCopies)}>
                    Turn off for {runnerList(onCopies)}
                </Button>
            </div>
        {/if}

        {#if loaded && live}
            {#if applying.length > 0}
                <ul class="mt-4 space-y-2">
                    {#each applying as { route: r, runners } (r.id)}
                        <li
                            class="rounded-[3px] bg-surface-sunken px-3 py-2 text-sm text-on-surface-muted"
                        >
                            <RuleSentence route={r} {notifiers} />
                            {#if several && runners.length < taskCopies.length}
                                <span class="block text-xs">Only on {runners.join(", ")}.</span>
                            {/if}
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

    <InboxTab
        {orgId}
        {canManage}
        filter={isTask ? { taskId: taskCopies.map((c) => c.id) } : { runnerId: id }}
        showRunner={several}
    />
</div>

<RouteForm
    bind:open={formOpen}
    {orgId}
    {notifiers}
    preset={isTask
        ? { runnerIds: taskCopies.map((c) => c.runnerId), taskGlob: taskName }
        : { runnerIds: [id] }}
    onSaved={load}
/>
