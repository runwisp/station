import { apiClient } from "#lib/api/client.js";
import { toTaskRun } from "#lib/api/mappers.js";
import { unwrap } from "#lib/api/errors.js";
import type { RunEvent, TaskRun } from "@runwisp/station-ui";
import type { FetchUsageFn, FindPage, FindQuery } from "@runwisp/ui";

// What the run page needs from the run's task: a service run's controls,
// the time limit, and whether a rerun can start.
export interface RunTaskInfo {
    kind?: string;
    enabled: boolean;
    /** false: runwisp.toml's manual_trigger is off. */
    manualTrigger?: boolean;
    desiredState?: "running" | "stopped";
    trashed: boolean;
    timeoutMs: number | null;
    /** The task's own input values: what a run without chosen inputs gets. */
    inputValues: Record<string, string>;
}

export function toRunTaskInfo(t: {
    kind?: string;
    enabled: boolean;
    manualTrigger?: boolean;
    desiredState?: string;
    deletedAt?: string;
    timeout?: number;
    inputValues?: Record<string, string>;
}): RunTaskInfo {
    return {
        kind: t.kind,
        enabled: t.enabled,
        manualTrigger: t.manualTrigger,
        desiredState: (t.desiredState || undefined) as RunTaskInfo["desiredState"],
        trashed: !!t.deletedAt,
        timeoutMs: t.timeout ?? null,
        inputValues: t.inputValues ?? {},
    };
}

export interface RunDetail {
    run: TaskRun;
    inputs: Record<string, string> | null;
}

// fetchRunDetail reads one run with the names of who started and stopped it.
export async function fetchRunDetail(
    orgId: string,
    taskId: string,
    runId: string,
): Promise<RunDetail> {
    const e = unwrap(
        await apiClient.GET("/api/v1/orgs/{orgId}/tasks/{taskId}/runs/{runId}", {
            params: { path: { orgId, taskId, runId } },
        }),
    ).run;
    return {
        run: {
            ...toTaskRun(e),
            runBy: actorName(e.triggeredByUserId, e.triggeredByUserName),
            stoppedBy: actorName(e.stoppedByUserId, e.stoppedByUserName),
        },
        inputs: e.inputValues ?? null,
    };
}

// The server names the user behind an id; an id it can't name belongs to
// a deleted user.
function actorName(id?: string, name?: string): string | null {
    return id ? name || "deleted user" : null;
}

// stopRun asks for a run to stop: "stopping" when the request was taken,
// "noop" when the run had already ended.
export async function stopRun(
    orgId: string,
    runnerId: string,
    runId: string,
): Promise<"stopping" | "noop"> {
    const res = unwrap(
        await apiClient.POST("/api/v1/orgs/{orgId}/runners/{runnerId}/runs/{runId}/stop", {
            params: { path: { orgId, runnerId, runId } },
            body: {},
        }),
    );
    // 202 carries an outcome body (stopping); 204 noop has none.
    return res?.outcome ?? "noop";
}

// fetchRunEvents reads a run's lifecycle timeline.
export async function fetchRunEvents(
    orgId: string,
    runnerId: string,
    runId: string,
): Promise<RunEvent[]> {
    const res = unwrap(
        await apiClient.GET("/api/v1/orgs/{orgId}/runners/{runnerId}/runs/{runId}/events", {
            params: { path: { orgId, runnerId, runId } },
        }),
    );
    return (res.events ?? []).map((e) => ({
        id: e.id,
        ts: e.ts,
        kind: e.kind,
        detail: e.detail ?? null,
    }));
}

// fetchRunUsage reads a run's CPU and memory history, from since on when given.
export async function fetchRunUsage(
    orgId: string,
    runnerId: string,
    ...[runId, since]: Parameters<FetchUsageFn>
): ReturnType<FetchUsageFn> {
    return unwrap(
        await apiClient.GET("/api/v1/orgs/{orgId}/runners/{runnerId}/runs/{runId}/usage", {
            params: { path: { orgId, runnerId, runId }, query: { since: since?.toISOString() } },
        }),
    ).points;
}

// As many runs as Overview reads, so a streak here is rarely shorter than there.
const WINDOW = 100;

export interface RunNeighbours {
    runs: TaskRun[];
    /** runs reaches back to the task's first run. */
    complete: boolean;
}

// loadRunNeighbours fetches a window of the task's runs around the given
// one, newest first, for prev/next and the "is this normal?" hints.
export async function loadRunNeighbours(
    orgId: string,
    taskId: string,
    run: Pick<TaskRun, "id">,
): Promise<RunNeighbours | null> {
    const res = await apiClient.GET("/api/v1/orgs/{orgId}/tasks/{taskId}/runs", {
        params: { path: { orgId, taskId }, query: { around: run.id, limit: WINDOW } },
    });
    if (!res.data) return null;
    return { runs: res.data.runs.map(toTaskRun), complete: res.data.reachesFirst ?? false };
}

// findInRunLog greps one run's log on the station (its stored copy, else the
// runner's) for the console's find bar, one page at a time.
export async function findInRunLog(
    orgId: string,
    runnerId: string,
    runId: string,
    query: FindQuery,
): Promise<FindPage> {
    const res = await apiClient.GET(
        "/api/v1/orgs/{orgId}/runners/{runnerId}/runs/{runId}/logs/search",
        {
            params: {
                path: { orgId, runnerId, runId },
                query: {
                    q: query.q,
                    regex: query.regex,
                    case: query.case,
                    limit: query.limit,
                    fromLine: query.cursor === undefined ? undefined : Number(query.cursor),
                },
            },
        },
    );
    if (!res.data) throw new Error(`log search failed: ${res.response.status}`);
    const { hits, exhausted, nextLine } = res.data;
    return {
        items: (hits ?? []).map((h) => ({ n: h.n })),
        nextCursor: exhausted || nextLine == null ? undefined : String(nextLine),
    };
}
