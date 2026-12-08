// The org-wide log search's form and results, as OrgLogSearch shows them.
// The dashboard fills them from the search's SSE stream (apps/dash
// src/lib/log-search.ts), whose events these mirror.

/** The time range: a preset back from now, or custom bounds. */
export type LogSearchRange = "any" | "1h" | "24h" | "7d" | "30d" | "custom";

/** What the search form holds. The page keeps it in the URL. */
export interface OrgLogSearchFilters {
    q: string;
    caseSensitive: boolean;
    /** A task ID, or "" for every task. */
    task: string;
    /** A runner ID, or "" for every runner. */
    runner: string;
    range: LogSearchRange;
    /** The custom range's bounds on the run start, unix ms. */
    from?: number;
    to?: number;
}

export type LogSearchSourceKind = "runner" | "index";

/** Where one source stands: one runner's local logs, or the stored logs. */
export interface LogSearchSource {
    source: LogSearchSourceKind;
    /** A runner's ID and name. A runner error without them covers every runner. */
    runnerId?: string;
    name?: string;
    state: "searching" | "done" | "not_searched" | "timeout" | "error" | "unavailable";
    reason?: string;
    code?: string;
    progress: { runsScanned: number; runsTotal: number; bytesScanned: number };
    /** The stored logs are searched a day at a time, newest first. */
    days?: { scanned: number; total: number };
}

export interface LogSearchLine {
    /** The absolute line number in the run's log, from 0. */
    n: number;
    ts?: number;
    stream: string;
    text: string;
    continued?: boolean;
    /** The text was cut off at 4 KiB. */
    truncated?: boolean;
}

export interface LogSearchHit {
    line: LogSearchLine;
    before: LogSearchLine[];
    after: LogSearchLine[];
}

/** One run's hits in arrival order, and the sources they came from. */
export interface LogSearchRun {
    runId: string;
    taskId: string;
    taskName: string;
    runnerId: string;
    /** The run's number within its task, when it has one. */
    taskCounter?: number;
    /** When the run started, ISO. */
    startedAt?: string;
    sources: LogSearchSourceKind[];
    hits: LogSearchHit[];
}

export interface LogSearchResults {
    status: "idle" | "searching" | "done" | "failed";
    /** Why it failed. invalid: the station refused the query itself. */
    error?: string;
    invalid?: boolean;
    runners: LogSearchSource[];
    /** The stored logs, once that source reports. */
    index: LogSearchSource | null;
    runs: LogSearchRun[];
    hitCount: number;
    truncated: boolean;
    /** The user stopped it; the hits are those found until then. */
    stopped?: boolean;
    /** The query found nothing, so these are the results of `to`, its terms
     * with their ends opened by `*` (see widenQuery). */
    widened?: { from: string; to: string };
    elapsedMs?: number;
    /** Where the next page of stored logs starts; unset on the last page. */
    next?: string;
    /** A next page is loading; the results so far stay on show. */
    loadingMore?: boolean;
}
