// Bridges RunHistory's typed RunQuery to the generic URL-synced
// TableQuery (see table-state.ts). The task, runner and org-wide routes use
// it, so the runs filter and sort survive reload and are shareable, with the
// page itself as its cursor trail (?after=).

import { savedPageSize, type RunBulkOp, type RunQuery, type TaskRun } from "@runwisp/station-ui";
import { toast } from "@runwisp/ui/utils/toast.svelte.js";
import { bulkRuns } from "./api/client";
import { toastError } from "./api/errors";
import { bulkSkips } from "./bulk-skips";
import { readTableQuery, sameTableQuery, writeTableQuery, type TableQuery } from "./table-state";

const DEFAULTS = {
    sortKey: "startedAt",
    sortDir: "desc" as const,
    get pageSize() {
        return savedPageSize();
    },
};

function toRunQuery(tq: TableQuery): RunQuery {
    const exit = tq.values.exitCode ? Number.parseInt(tq.values.exitCode, 10) : undefined;
    return {
        pageSize: tq.pageSize,
        sortKey: tq.sortKey === "duration" ? "duration" : "startedAt",
        sortDirection: tq.sortDir ?? "desc",
        status: (tq.values.status as RunQuery["status"]) || undefined,
        trigger: (tq.values.trigger as RunQuery["trigger"]) || undefined,
        exitCode: exit !== undefined && !Number.isNaN(exit) ? exit : undefined,
        dateFrom: tq.values.startedAtFrom || undefined,
        dateTo: tq.values.startedAtTo || undefined,
        taskId: tq.values.taskId || undefined,
        runnerId: tq.values.runnerId || undefined,
        deleted: tq.values.deleted === "true" ? true : undefined,
    };
}

function toTableQuery(q: RunQuery): TableQuery {
    return {
        values: {
            status: q.status ?? "",
            trigger: q.trigger ?? "",
            exitCode: q.exitCode?.toString() ?? "",
            startedAtFrom: q.dateFrom ?? "",
            startedAtTo: q.dateTo ?? "",
            taskId: q.taskId ?? "",
            runnerId: q.runnerId ?? "",
            deleted: q.deleted ? "true" : "",
        },
        sortKey: q.sortKey,
        sortDir: q.sortDirection,
        page: 1,
        pageSize: q.pageSize,
    };
}

export function readRunQuery(sp?: Pick<URLSearchParams, "get" | "entries">): RunQuery {
    return toRunQuery(readTableQuery(DEFAULTS, sp));
}

/** Mirrors the query and the page on screen (its cursor trail) to the URL. */
// extra: more page params to keep, such as the task page's ?runners=.
export function writeRunQuery(
    q: RunQuery,
    trail: string[] = [],
    extra: Record<string, string | string[]> = {},
): void {
    writeTableQuery(toTableQuery(q), DEFAULTS, { after: trail, ...extra });
}

export function sameRunQuery(a: RunQuery, b: RunQuery): boolean {
    return sameTableQuery(toTableQuery(a), toTableQuery(b), DEFAULTS);
}

/** The REST params of one page of a run list (org, task or runner). */
export function runListParams(q: RunQuery, after: string | undefined) {
    return {
        limit: q.pageSize,
        after,
        status: q.status || undefined,
        trigger: q.trigger || undefined,
        exitCode: q.exitCode?.toString(),
        dateFrom: q.dateFrom || undefined,
        dateTo: q.dateTo || undefined,
        sort: q.sortKey === "duration" ? ("duration" as const) : ("created" as const),
        dir: q.sortDirection,
        deleted: q.deleted || undefined,
    };
}

const BULK_VERB: Record<RunBulkOp, [doing: string, done: string]> = {
    rerun: ["rerun", "rerun"],
    cancel: ["stop", "stopped"],
    delete: ["delete", "moved to Deleted"],
    restore: ["restore", "restored"],
};

// runBulk applies a bulk run op for the task and org-wide runs lists, says how
// many rows changed and which were skipped and why (runs: the rows on screen,
// to name them), offers Undo for a delete (deleted runs sit in the trash until
// retention purges them), then reloads. It rethrows a failure so RunHistory
// keeps the selection.
export async function runBulk(
    orgId: string,
    op: RunBulkOp,
    ids: string[],
    reload: () => unknown,
    runs: TaskRun[] = [],
): Promise<void> {
    const [doing, done] = BULK_VERB[op];
    let applied: number;
    let skipped: string;
    try {
        const res = await bulkRuns(orgId, op, ids);
        applied = res.applied;
        skipped = bulkSkips(res.results, runs);
    } catch (err) {
        toastError(err, `Couldn't ${doing} the runs.`);
        throw err;
    }
    const undo =
        op === "delete" && applied > 0
            ? { label: "Undo", onClick: () => void runBulk(orgId, "restore", ids, reload, runs) }
            : undefined;
    if (applied === ids.length) {
        toast.success(`${applied} run${applied === 1 ? "" : "s"} ${done}.`, { action: undo });
    } else {
        toast.info(`${applied} of ${ids.length} ${done}. Skipped ${skipped}`, {
            action: undo,
        });
    }
    await reload();
}
