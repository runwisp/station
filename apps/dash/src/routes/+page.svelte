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

