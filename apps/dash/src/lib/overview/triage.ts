import { runNumber } from "@runwisp/station-common";
import { failed as countsAsFailure } from "@runwisp/station-ui/components/tasks/run-context.js";
import {
    crashLoopText,
    getStatusDisplay,
    serviceCrashLoop,
    serviceListState,
} from "@runwisp/station-ui/components/tasks/status-display.js";

import { toServiceStatus } from "#lib/api/mappers.js";
import type { components } from "#lib/api/schema.js";

type RunDTO = components["schemas"]["RunDTO"];
type TaskListItemDTO = components["schemas"]["TaskListItemDTO"];

// A task's failed runs inside the summary window since it last succeeded or
// ran, folded into one attention row: the newest failure (linked, with the
// exit code / reason that explains it) and how many there were. Grouped per
// task: wp-cron failing on two runners is two problems, each owned by its own
// site.
export type FailureRow = {
    /** The newest failed run. */
    id: string;
    taskId: string;
    runnerId: string;
    name: string;
    /** The newest failure's run number: "#42". */
    number: string;
    /** Failures of this task in the window since it last ran healthy. */
    count: number;
    /** The newest failure's status, as the runs list names it: "Crashed". */
    statusLabel: string;
    statusDescription: string;
    exitCode: number | null;
    reason: string | null;
    /** The run ended without ever starting. */
    neverStarted: boolean;
    at: Date;
};

/** A service that keeps dying or was given up on, in the tasks list's words. */
export type CrashingService = {
    taskId: string;
    runnerId: string;
    name: string;
    /** "Crashing", "Exits too soon", "Fatal". */
    label: string;
    /** Text colour class for label. */
    tone: string;
    /** "3 failed starts in a row · exit 1"; "" when the runner didn't say. */
    detail: string;
};

export function execTime(e: RunDTO): Date {
    return new Date(e.startedAt ?? e.createdAt);
}

// Folds failed runs (newest first) into one row per task, keeping the
// newest run's details. Rows stay newest-first.
export function groupFailures(failed: RunDTO[]): FailureRow[] {
    const byTask = new Map<string, FailureRow>();
    for (const e of failed) {
        const row = byTask.get(e.taskId);
        if (row) {
            // The runs the run page's "3rd failure in a row" counts.
            if (countsAsFailure(e)) row.count++;
            continue;
        }
        byTask.set(e.taskId, {
            id: e.id,
            taskId: e.taskId,
            runnerId: e.runnerId,
            name: e.taskDisplayName ?? e.taskName ?? e.taskId,
            number: runNumber(e),
            count: 1,
            statusLabel: getStatusDisplay(e.status).label,
            statusDescription: getStatusDisplay(e.status).description,
            exitCode: e.exitCode ?? null,
            reason: e.endReason ?? null,
            neverStarted: !e.startedAt,
            at: execTime(e),
        });
    }
    return [...byTask.values()];
}

// The services in trouble. One without a snapshot (its runner is offline, or
// it hasn't reported) isn't: nothing says how it is doing.
export function crashingServices(services: TaskListItemDTO[]): CrashingService[] {
    return services.flatMap((t) => {
        if (!t.serviceStatus) return [];
        const status = toServiceStatus(t.serviceStatus);
        const loop = serviceCrashLoop(status);
        if (status.state !== "fatal" && (!loop || status.state === "stopped")) return [];
        const { label, tone } = serviceListState(status);
        return {
            taskId: t.id,
            runnerId: t.runnerId,
            name: t.displayName,
            label,
            tone,
            detail: loop ? crashLoopText(loop) : "",
        };
    });
}

/** A runner with so many tasks in trouble that they share one row. */
export type FailingRunner = {
    runnerId: string;
    names: string[];
    href: string;
};

// A runner's tasks in trouble get a row each up to this many.
const ROWS_PER_RUNNER = 2;

// Folds each runner with more than two tasks in trouble into one row, so one
// bad machine can't fill the page. The rest keep their own rows, in order.
export function foldByRunner(crashing: CrashingService[], failures: FailureRow[]) {
    const byRunner = Map.groupBy([...crashing, ...failures], (t) => t.runnerId);
    const folds = (t: { runnerId: string }) => byRunner.get(t.runnerId)!.length > ROWS_PER_RUNNER;
    const runners: FailingRunner[] = [...byRunner]
        .filter(([, tasks]) => tasks.length > ROWS_PER_RUNNER)
        .map(([runnerId, tasks]) => ({
            runnerId,
            names: tasks.map((t) => t.name),
            // The failing filter goes by the last run, which a service that
            // exits 0 too soon passes: with one of those, show every task.
            href:
                `/tasks?runner=${encodeURIComponent(runnerId)}` +
                (crashing.some((s) => s.runnerId === runnerId) ? "" : "&status=failing"),
        }));
    return {
        runners,
        crashing: crashing.filter((s) => !folds(s)),
        failures: failures.filter((f) => !folds(f)),
    };
}
