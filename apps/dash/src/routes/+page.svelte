<script lang="ts">
    import { liveRefresh } from "#lib/live-refresh.js";
    import { PageContainer, PageHeader, Alert, StatusDot } from "@runwisp/ui";
    import { TaskRef } from "@runwisp/station-ui";
    import type { StatusDotTone } from "@runwisp/ui";
    import { ArrowRight } from "@lucide/svelte";

    import { errorMessage } from "#lib/api/errors.js";
    import { can, missingToConnectRunner } from "#lib/auth/permissions.js";
    import Attention from "#lib/overview/Attention.svelte";
    import RunStats from "#lib/overview/RunStats.svelte";
    import Services from "#lib/overview/Services.svelte";
    import RecentRuns from "#lib/overview/RecentRuns.svelte";
    import Runners from "#lib/overview/Runners.svelte";
    import {
        fetchOverview,
        type RunRow,
        type RunnerRow,
        type RunSummary,
        type UpcomingRow,
        type FailureRow,
    } from "#lib/api/overview.js";
    import { untrack } from "svelte";
    import type { PageData } from "./$types";

    let { data }: { data: PageData } = $props();
    let user = $derived(data.user);
    let canConnectRunner = $derived(!missingToConnectRunner(user?.permissions ?? []));
    let canCreateTasks = $derived(can(user?.permissions ?? [], "tasks.manage.create"));
    let canReadTasks = $derived(can(user?.permissions ?? [], "tasks.read"));
    let canReadRunners = $derived(can(user?.permissions ?? [], "runners.read"));

    let runs = $state<RunRow[]>([]);
    let services = $state<RunRow[]>([]);
    let serviceTotal = $state(0);
    let runners = $state<RunnerRow[]>([]);
    let runnerTotal = $state(0);
    let onlineTotal = $state(0);
    let offlineTotal = $state(0);
    let taskTotal = $state(0);
    let summary = $state<RunSummary | null>(null);
    let upcoming = $state<UpcomingRow[]>([]);
    let failures = $state<FailureRow[]>([]);

    let loading = $state(false);
    let loadError = $state<string | null>(null);
    let loadedAt = $state<number | null>(null);

    // Adopt the load's snapshot before the page renders; refreshes replace it.
    $effect.pre(() => {
        const { overview, loadedAt: at, loadError: error } = data;
        untrack(() => {
            loadError = error;
            loadedAt = at;
            if (overview)
                ({
                    runs,
                    services,
                    serviceTotal,
                    runners,
                    runnerTotal,
                    onlineTotal,
                    offlineTotal,
                    taskTotal,
                    summary,
                    upcoming,
                    failures,
                } = overview);
        });
    });

    // A second-resolution clock so countdowns, relative times, running
    // elapsed times and the freshness readout re-render without re-fetching. A render timer, not a data poll: no
    // network traffic, cleaned up on unmount.
    let now = $state(Date.now());
    $effect(() => {
        const id = setInterval(() => (now = Date.now()), 1000);
        return () => clearInterval(id);
    });

    // Fleet rollups. Offline runners (enabled but disconnected) lead Needs
    // attention: they silently block scheduled work. One with no tasks and
    // nothing queued blocks nothing, so it only shows red in the runner list
    // instead of raising an alarm.
    const isDown = (r: RunnerRow) =>
        r.statusLabel === "Offline" || r.statusLabel === "Not connected yet";
    const offlineRunners = $derived(
        runners.filter((r) => isDown(r) && (r.taskCount > 0 || r.queued > 0)),
    );
    // An upcoming run on a down runner waits for it instead of counting down.
    const downIds = $derived(new Set(runners.filter(isDown).map((r) => r.id)));

    // Runs blocked on a down runner are counted in Needs attention; Up next
    // lists only what will actually fire.
    const upcomingLive = $derived(upcoming.filter((r) => !downIds.has(r.runnerId)).slice(0, 5));

    // First-run checklist: shown until the org has a runner and a task, so a
    // brand-new org gets next steps instead of a green all-clear.
    const setupSteps = $derived([
        {
            label: "Connect a runner",
            detail: "Install the RunWisp daemon on a machine that will run your tasks.",
            done: runnerTotal > 0,
            href: "/runners/connect",
        },
        {
            label: "Bring it online",
            detail: "Run the connect command on that machine; it shows up here once it dials in.",
            done: onlineTotal > 0,
            href: runners.length > 0 ? `/runners/${runners[0].id}` : "/runners/connect",
        },
        {
            label: "Add a task",
            detail: "Create one here with a script and an optional schedule, or define it in the runner's runwisp.toml and it syncs on its own.",
            done: taskTotal > 0,
            href: "/tasks/new",
        },
    ]);
    // Only judged when both lists are readable; a custom role missing one would
    // otherwise always look like a brand-new org.
    const needsSetup = $derived(
        loadedAt !== null &&
            canReadTasks &&
            canReadRunners &&
            (runnerTotal === 0 || taskTotal === 0),
    );

    // The Needs attention card says what is wrong; a headline above it would
    // only repeat it. So the headline speaks only when that card is absent:
    // while loading, when the load failed, and for the all-clear.
    const attention = $derived(needsSetup || offlineRunners.length > 0 || failures.length > 0);
    const verdict = $derived.by(() => {
        if (loadedAt === null) {
            return {
                tone: "info" as const,
                title: loadError ? "Status unknown" : "Checking…",
                sub: loadError ? "The overview couldn't be loaded." : "Loading your fleet status.",
            };
        }
        if (attention) return null;
        return {
            tone: "ok" as const,
            title: "All runners connected",
            sub: "No task has an unresolved failure.",
        };
    });

    // Terse relative time ("just now", "4m ago") that ticks with `now`; `exact`
    // counts seconds instead, since an offline runner was never seen "just now".
    function relShort(date: Date, exact = false): string {
        const s = Math.max(0, Math.round((now - date.getTime()) / 1000));
        if (exact && s < 60) return `${s}s ago`;
        if (s < 45) return "just now";
        const m = Math.round(s / 60);
        if (m < 60) return `${m}m ago`;
        const h = Math.round(m / 60);
        if (h < 24) return `${h}h ago`;
        const d = Math.round(h / 24);
        if (d < 7) return `${d}d ago`;
        return `${Math.round(d / 7)}w ago`;
    }

    // Compact forward countdown for upcoming scheduled fires.
    function countdown(date: Date): string {
        const s = Math.round((date.getTime() - now) / 1000);
        if (s <= 0) return "due now";
        if (s < 60) return `in ${s}s`;
        const m = Math.floor(s / 60);
        if (m < 60) return `in ${m}m`;
        const h = Math.floor(m / 60);
        if (h < 24) return `in ${h}h ${m % 60}m`;
        const d = Math.floor(h / 24);
        return `in ${d}d ${h % 24}h`;
    }

    // Running services have their own card, so they don't crowd out finished
    // runs. Recent runs folds the rest and shows as many rows as fit.
    const recent = $derived(
        runs.filter((r) => !(r.trigger === "service" && r.status === "running")),
    );

    const verdictDot: Record<"ok" | "info", StatusDotTone> = {
        ok: "success",
        info: "primary",
    };

    function clockTime(date: Date): string {
        return date.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", hour12: false });
    }

    // A background refetch keeps the current data on screen and stays quiet:
    // no spinner, and a failure only shows if nothing was loaded yet.
    let refetching = false;
    async function loadOverview(background = false) {
        if (!user?.activeOrgId || refetching) return;
        refetching = true;
        if (!background) {
            loading = true;
            loadError = null;
        }
        try {
            ({
                runs,
                services,
                serviceTotal,
                runners,
                runnerTotal,
                onlineTotal,
                offlineTotal,
                taskTotal,
                summary,
                upcoming,
                failures,
            } = await fetchOverview(user.activeOrgId, {
                tasks: canReadTasks,
                runners: canReadRunners,
            }));
            loadedAt = Date.now();
            // Clears a failed first load once a background refetch lands.
            loadError = null;
        } catch (err) {
            if (!background || loadedAt === null)
                loadError = errorMessage(err, "Failed to load the overview.");
        } finally {
            loading = false;
            refetching = false;
        }
    }

    // The overview is a snapshot, not a stream: refetch every 30s while the
    // tab is visible, and when the window regains focus.
    $effect(() => {
        if (!user?.activeOrgId) return;
        return liveRefresh(() => loadOverview(true), 30_000);
    });
    // Only worth saying how old the data is once it is old.
    const stale = $derived(loadedAt !== null && now - loadedAt > 60_000);
</script>

{#snippet upcomingRow(row: UpcomingRow)}
    <a
        href={`/tasks/${row.taskId}`}
        class="flex items-center gap-3 px-4 py-2.5 hover:bevel-neutral"
    >
        <TaskRef runnerId={row.runnerId} name={row.name} class="flex-1 text-sm text-on-surface" />
        <span
            class="shrink-0 font-mono text-xs text-on-surface-muted tabular-nums"
            title={`${clockTime(row.nextRun)} · ${row.nextRun.toLocaleString()}`}
            >{countdown(row.nextRun)}</span
        >
    </a>
{/snippet}

{#snippet panelHead(title: string, href: string, meta?: string)}
    <div class="flex items-center gap-2 border-b border-outline-faint px-4 py-3">
        <h2 class="flex-1 text-sm text-on-surface">{title}</h2>
        {#if meta}
            <span class="font-mono text-xs text-on-surface-faint tabular-nums">{meta}</span>
        {/if}
        <a {href} class="flex items-center gap-1 text-xs text-on-surface-muted hover:text-primary">
            View all <ArrowRight size={12} />
        </a>
    </div>
{/snippet}

{#if user && user.activeOrgId}
    <PageContainer class="space-y-5">
        <PageHeader title="Overview">
            {#snippet subtitle()}
                {#if verdict}
                    <span class="flex items-center gap-2">
                        <StatusDot tone={verdictDot[verdict.tone]} />
                        <span class="font-medium text-on-surface">{verdict.title}</span>
                        <span class="hidden text-on-surface-faint sm:inline">·</span>
                        <span class="hidden sm:inline">{verdict.sub}</span>
                    </span>
                {/if}
            {/snippet}
            {#snippet actions()}
                <span class="hidden text-xs text-on-surface-faint sm:inline">
                    {#if stale && loadedAt}updated {relShort(new Date(loadedAt))}{/if}
                </span>
            {/snippet}
        </PageHeader>

        {#if loadError}
            <Alert variant="danger" title="Couldn't load the overview">
                {loadError}
            </Alert>
        {/if}

        <Attention {offlineRunners} {failures} {relShort} {needsSetup} {setupSteps} />

        <!-- An org with no runs has no stats: "no failures" and "backlog clear"
             would be true but meaningless there. -->
        {#if summary && (summary.total > 0 || summary.active > 0 || summary.pending > 0)}
            <RunStats
                {summary}
                {runs}
                {serviceTotal}
                offlineCount={offlineRunners.length}
                {relShort}
            />
        {/if}

        <!-- Every card sits in a cell that casts its lift (theme.css `lift`), so
             no card's shadow falls on its neighbour. -->
        <div class="grid gap-5 lg:grid-cols-[minmax(0,1.8fr)_minmax(0,1fr)]">
            <!-- While the Get started checklist shows, its steps are the call to
                 action; empty cards repeating "connect a runner" are noise. -->
            <!-- A failed first load already has its alert; "No runs yet" under
                 it would be false. -->
            {#if canReadTasks && !(needsSetup && runs.length === 0) && !(loadError && loadedAt === null)}
                <div class="lg:flex lg:flex-col">
                    <RecentRuns
                        runs={recent}
                        {loading}
                        canCreate={canCreateTasks && runners.length > 0}
                        {now}
                        {relShort}
                    />
                </div>
            {/if}

            <div class="space-y-5 lg:self-start">
                <!-- Both cards wait for the first load, so they can't flash
                     "No runners connected yet" / "Nothing scheduled". -->
                {#if loadedAt !== null && canReadRunners && !(needsSetup && runners.length === 0)}
                    <Runners
                        {runners}
                        total={runnerTotal}
                        online={onlineTotal}
                        enabled={onlineTotal + offlineTotal}
                        canConnect={canConnectRunner}
                        {relShort}
                    />
                {/if}

                <!-- Standing state, so it sits with Runners and Up next; Recent
                     runs keeps the main column. -->
                {#if canReadTasks && services.length > 0}
                    <Services {services} total={serviceTotal} {now} />
                {/if}

                {#if loadedAt !== null && canReadTasks && !needsSetup}
                    <div class="lift relative rounded-[3px]">
                        <section
                            class="overflow-hidden rounded-[3px] bg-surface-raised shadow-card"
                        >
                            {@render panelHead("Up next", "/tasks")}
                            {#if upcomingLive.length === 0}
                                <p class="px-4 py-8 text-center text-sm text-on-surface-faint">
                                    {upcoming.length
                                        ? "Everything scheduled waits for an offline runner."
                                        : "Nothing scheduled."}
                                </p>
                            {:else}
                                <div class="divide-y divide-outline-faint">
                                    <!-- A task shows once per schedule, and two can fire at once, so
                                     neither taskId nor the time is unique. -->
                                    {#each upcomingLive as row, i (i)}
                                        {@render upcomingRow(row)}
                                    {/each}
                                </div>
                            {/if}
                        </section>
                    </div>
                {/if}
            </div>
        </div>
    </PageContainer>
{/if}
