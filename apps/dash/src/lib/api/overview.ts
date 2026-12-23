import { getStatusDisplay } from "@runwisp/station-ui";
import { runnerStatus, type RunnerTone } from "@runwisp/station-ui/components/runners/presence.js";
import { runNumber } from "@runwisp/station-common";

import { apiClient } from "#lib/api/client.js";
import { unwrap } from "#lib/api/errors.js";
import type { components } from "#lib/api/schema.js";
import { checkInAlerts, type CheckInAlert } from "#lib/checkins/checkins.js";
import { fetchCheckIns } from "#lib/checkins/api.js";
import {
    crashingServices,
    execTime,
    groupFailures,
    type CrashingService,
    type FailureRow,
} from "#lib/overview/triage.js";

type RunDTO = components["schemas"]["RunDTO"];
type StatusVariant = ReturnType<typeof getStatusDisplay>["statusVariant"];

export type RunRow = {
    id: string;
    taskId: string;
    /** Shown as runner/name and the run number: "acme-wordpress/wp-cron #42". */
    runnerId: string;
    name: string;
    number: string;
    trigger: string;
    status: StatusVariant;
    statusLabel: string;
    /** What statusLabel means, for its tooltip. */
    statusDescription: string;
    startedAt: Date;
    durationMs: number;
};

// One upcoming scheduled fire, from the tasks/upcoming endpoint.
export type UpcomingRow = {
    taskId: string;
    runnerId: string;
    name: string;
    nextRun: Date;
};

export type RunnerRow = {
    id: string;
    /** The runners list's wording and colour: Online, Offline, Not connected yet, Disabled. */
    tone: RunnerTone;
    statusLabel: string;
    lastSeen: Date | null;
    // Pending runs assigned to this runner, and how many tasks target it:
    // an offline runner with a non-zero queue is silently blocking work.
    queued: number;
    taskCount: number;
};

export type RunSummary = {
    /** total/succeeded/failed/successRate/lastFailureAt cover this many hours; active/pending are all-time. */
    windowHours: number;
    total: number;
    succeeded: number;
    failed: number;
    active: number;
    pending: number;
    successRate: number | null;
    lastFailureAt: Date | null;
    avgSuccessDurationMs: number | null;
    /** Runs per hour over the last 24, oldest first; the last is the current hour. */
    hours: RunHour[];
};

export type RunHour = { start: Date; succeeded: number; failed: number; other: number };

export type OverviewData = {
    /** Newest first, up to OVERVIEW_RUNS. */
    runs: RunRow[];
    /** Every running service run, up to SERVICE_RUNS, newest first. */
    services: RunRow[];
    /** All running services; services stops at SERVICE_RUNS. */
    serviceTotal: number;
    /** Services that keep crashing or were given up on, running right now or not. */
    crashing: CrashingService[];
    /** Up to RUNNER_ROWS of each: offline, online, any. */
    runners: RunnerRow[];
    /** Whole-org counts; online and offline count enabled runners only. */
    runnerTotal: number;
    onlineTotal: number;
    offlineTotal: number;
    taskTotal: number;
    summary: RunSummary | null;
    upcoming: UpcomingRow[];
    failures: FailureRow[];
    checkInAlerts: CheckInAlert[];
};

// The API's maximum: Up next drops fires on down runners and shows 5, so a
// busy offline runner can't crowd out every live one.
const UPCOMING_LIMIT = 20;
// One org-wide page feeds the activity list, the run-history strip and the
// latest-per-task lookup. A task whose last run fell outside this window
// simply shows no last-run.
const OVERVIEW_RUNS = 100;
const RUNNER_ROWS = 8;
// Fetched on their own: a service started days ago falls out of the recent page.
const SERVICE_RUNS = 50;
// The API's maximum. Service health lives in the hub's memory, so the station
// can't filter by it: read the services and pick out the ones in trouble.
// ponytail: the first 200 services; page through when an org has more.
const SERVICE_TASKS = 200;

function toRunRow(e: RunDTO): RunRow {
    const display = getStatusDisplay(e.status);
    return {
        id: e.id,
        taskId: e.taskId,
        runnerId: e.runnerId,
        name: e.taskDisplayName ?? e.taskName ?? e.taskId,
        number: runNumber(e),
        trigger: e.trigger,
        status: display.statusVariant,
        statusLabel: display.label,
        statusDescription: display.description,
        startedAt: execTime(e),
        durationMs: e.durationMs ?? 0,
    };
}

// Loads the dashboard overview for one org: recent runs, task last-run
// state, and runner online/offline status. Each card is one org-wide query,
// no per-runner fan-out: runs from the recent-runs endpoint,
// online/last-seen from the org-wide live-connections registry (the canonical
// liveness source, same one the runner detail page uses).
export async function fetchOverview(
    orgId: string,
    access: { tasks: boolean; runners: boolean; checkIns: boolean },
): Promise<OverviewData> {
    // A custom role may lack tasks.read or runners.read; skip what it can't
    // read so the rest of the overview still loads.
    const ifTasks = <T>(load: () => Promise<T>) => (access.tasks ? load() : null);
    const ifRunners = <T>(load: () => Promise<T>) => (access.runners ? load() : null);
    const runnersWhere = (status?: "online" | "offline", limit = 50) =>
        ifRunners(() =>
            apiClient
                .GET("/api/v1/orgs/{orgId}/runners", {
                    params: { path: { orgId }, query: { status, limit } },
                })
                .then(unwrap),
        );
    const [
        taskRes,
        upcomingRes,
        allRes,
        onlineRes,
        offlineRes,
        execRes,
        serviceRes,
        serviceTaskRes,
        summaryRes,
        checkInRes,
    ] = await Promise.all([
        // Only the count: whether the org has a task yet.
        ifTasks(() =>
            apiClient
                .GET("/api/v1/orgs/{orgId}/tasks", {
                    params: { path: { orgId }, query: { limit: 1 } },
                })
                .then(unwrap),
        ),
        ifTasks(() =>
            apiClient
                .GET("/api/v1/orgs/{orgId}/tasks/upcoming", {
                    params: { path: { orgId }, query: { limit: UPCOMING_LIMIT } },
                })
                .then(unwrap),
        ),
        // The fleet card: offline runners first (they block work), then
        // online ones, then any other; the totals count the whole org.
        runnersWhere(undefined, RUNNER_ROWS),
        runnersWhere("online", RUNNER_ROWS),
        runnersWhere("offline"),
        ifTasks(() =>
            apiClient
                .GET("/api/v1/orgs/{orgId}/runs", {
                    params: { path: { orgId }, query: { limit: OVERVIEW_RUNS } },
                })
                .then(unwrap),
        ),
        ifTasks(() =>
            apiClient
                .GET("/api/v1/orgs/{orgId}/runs", {
                    params: {
                        path: { orgId },
                        query: { limit: SERVICE_RUNS, trigger: "service", status: "running" },
                    },
                })
                .then(unwrap),
        ),
        ifTasks(() =>
            apiClient
                .GET("/api/v1/orgs/{orgId}/tasks", {
                    params: { path: { orgId }, query: { kind: "service", limit: SERVICE_TASKS } },
                })
                .then(unwrap),
        ),
        ifTasks(() =>
            apiClient
                .GET("/api/v1/orgs/{orgId}/runs/summary", {
                    params: { path: { orgId } },
                })
                .then(unwrap),
        ),
        access.checkIns ? fetchCheckIns(orgId, { limit: 25 }) : null,
    ]);

    const seen = new Set<string>();
    const runnerList = [
        ...(offlineRes?.runners ?? []),
        ...(onlineRes?.runners ?? []),
        ...(allRes?.runners ?? []),
    ].filter((r) => !seen.has(r.id) && seen.add(r.id));

    // Endpoint returns newest-first already; keep it explicit so the slice and
    // latest-per-task reduction below don't depend on server ordering.
    const allExecs = (execRes?.runs ?? []).sort(
        (a, b) => execTime(b).getTime() - execTime(a).getTime(),
    );

    const runs = allExecs.map(toRunRow);
    const services = (serviceRes?.runs ?? []).map(toRunRow);
    const crashing = crashingServices(serviceTaskRes?.tasks ?? []);

    const upcoming: UpcomingRow[] = (upcomingRes?.upcoming ?? []).map((u) => ({
        taskId: u.taskId,
        runnerId: u.runnerId,
        name: u.displayName,
        nextRun: new Date(u.at),
    }));

    // Newest failed runs inside the summary window, carrying the exit code /
    // reason that explains the failure inline. Older failures are history,
    // not something to act on. So is a failure the task has since recovered
    // from: once a newer run of it succeeded or is running (a service that
    // came back up), its older failures drop out.
    const windowStart = Date.now() - (summaryRes?.summary.windowHours ?? 24) * 3_600_000;
    // A crashing service has its own row, whatever its newest run says.
    const recovered = new Set(crashing.map((s) => s.taskId));
    const failures = groupFailures(
        allExecs.filter((e) => {
            const v = getStatusDisplay(e.status).statusVariant;
            if (v === "success" || v === "running") recovered.add(e.taskId);
            return (
                v === "failed" && !recovered.has(e.taskId) && execTime(e).getTime() >= windowStart
            );
        }),
    );

    const runners: RunnerRow[] = runnerList.map((r) => {
        const lastBeat = r.lastHeartbeat ? Date.parse(r.lastHeartbeat) : undefined;
        const st = runnerStatus(r.enabled, r.activeConnections > 0, r.lastSeenAt);
        return {
            id: r.id,
            tone: st.tone,
            statusLabel: st.label,
            // The live heartbeat while connected, else when the newest connection
            // closed; null for a runner that never connected. (updatedAt is a
            // config edit time, not presence, so it must not stand in.)
            lastSeen:
                lastBeat !== undefined
                    ? new Date(lastBeat)
                    : r.lastSeenAt
                      ? new Date(r.lastSeenAt)
                      : null,
            queued: r.queuedRuns,
            taskCount: r.taskCount,
        };
    });

    const s = summaryRes?.summary;
    const summary: RunSummary | null = s
        ? {
              windowHours: s.windowHours,
              total: s.total,
              succeeded: s.succeeded,
              failed: s.failed,
              active: s.active,
              pending: s.pending,
              successRate: s.successRate ?? null,
              lastFailureAt: s.lastFailureAt ? new Date(s.lastFailureAt) : null,
              avgSuccessDurationMs: s.avgSuccessDurationMs ?? null,
              hours: s.hours.map((h) => ({ ...h, start: new Date(h.start) })),
          }
        : null;

    return {
        runs,
        services,
        serviceTotal: serviceRes?.total ?? services.length,
        crashing,
        runners,
        runnerTotal: allRes?.total ?? 0,
        onlineTotal: onlineRes?.total ?? 0,
        offlineTotal: offlineRes?.total ?? 0,
        taskTotal: taskRes?.total ?? 0,
        summary,
        upcoming,
        failures,
        checkInAlerts: checkInRes ? checkInAlerts(checkInRes) : [],
    };
}
