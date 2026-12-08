// The org-wide log search: its URL form, and its SSE stream
// (GET /api/v1/orgs/{orgId}/logs/search, see apps/backend/internal/services/
// api/sse/search_handler.go) folded into the LogSearchResults OrgLogSearch
// shows.
//
// The stream is read with fetch, not EventSource like the other streams:
// EventSource can't see the status or body of a refused request, and a bad
// query's 422 message belongs under the search box. It is one-shot: a search
// that ends, or drops, is not reconnected (that would run it again), and
// closing it cancels the search on the runners.

import { handleAuthRedirect } from "#lib/api/client.js";
import { widenQuery } from "@runwisp/station-ui";
import type {
    LogSearchLine,
    LogSearchRange,
    LogSearchResults,
    LogSearchRun,
    LogSearchSource,
    LogSearchSourceKind,
    OrgLogSearchFilters,
} from "@runwisp/station-ui";

const DEFAULT_RANGE: LogSearchRange = "7d";
const RANGES: LogSearchRange[] = ["any", "1h", "24h", "7d", "30d", "custom"];
const HOUR = 3_600_000;
const RANGE_MS: Partial<Record<LogSearchRange, number>> = {
    "1h": HOUR,
    "24h": 24 * HOUR,
    "7d": 7 * 24 * HOUR,
    "30d": 30 * 24 * HOUR,
};

const msParam = (v: string | null) => {
    const n = v ? Number(v) : NaN;
    return Number.isSafeInteger(n) && n >= 0 ? n : undefined;
};

/** The search a /logs/search URL describes. */
export function readLogSearch(sp: URLSearchParams): OrgLogSearchFilters {
    const range = sp.get("range") as LogSearchRange | null;
    const custom = range === "custom";
    return {
        q: sp.get("q") ?? "",
        caseSensitive: sp.get("case") === "true",
        task: sp.get("task") ?? "",
        runner: sp.get("runner") ?? "",
        range: range && RANGES.includes(range) ? range : DEFAULT_RANGE,
        from: custom ? msParam(sp.get("from")) : undefined,
        to: custom ? msParam(sp.get("to")) : undefined,
    };
}

// The query and filters, named the same in the page URL and the API's.
function searchParams(f: OrgLogSearchFilters): URLSearchParams {
    const sp = new URLSearchParams({ q: f.q });
    if (f.caseSensitive) sp.set("case", "true");
    if (f.task) sp.set("task", f.task);
    if (f.runner) sp.set("runner", f.runner);
    return sp;
}

/** The /logs/search URL of a search, to share or reload. */
export function logSearchHref(f: OrgLogSearchFilters): string {
    const sp = searchParams(f);
    if (f.range !== DEFAULT_RANGE) sp.set("range", f.range);
    if (f.range === "custom") {
        if (f.from !== undefined) sp.set("from", String(f.from));
        if (f.to !== undefined) sp.set("to", String(f.to));
    }
    return `/logs/search?${sp.toString()}`;
}

// The log search page for q, narrowed to scope when there is one.
export function logSearchFor(
    q: string,
    scope: { kind: "task" | "runner"; id: string } | null,
): string {
    return logSearchHref({
        ...readLogSearch(new URLSearchParams()),
        q,
        task: scope?.kind === "task" ? scope.id : "",
        runner: scope?.kind === "runner" ? scope.id : "",
    });
}

export const idleLogSearch: LogSearchResults = {
    status: "idle",
    runners: [],
    index: null,
    runs: [],
    hitCount: 0,
    truncated: false,
};

interface Hit {
    runId: string;
    taskId: string;
    taskName: string;
    runnerId: string;
    taskCounter?: number;
    startedAt?: string;
    line: LogSearchLine;
    before: LogSearchLine[];
    after: LogSearchLine[];
}

interface HitsEvent {
    source: LogSearchSourceKind;
    hits: Hit[];
}

// A runner's newer state replaces its older one; the index has one slot.
function onSource(r: LogSearchResults, s: LogSearchSource): LogSearchResults {
    if (s.source === "index") return { ...r, index: s };
    const key = s.runnerId ?? "";
    const known = r.runners.some((x) => (x.runnerId ?? "") === key);
    const runners = known
        ? r.runners.map((x) => ((x.runnerId ?? "") === key ? s : x))
        : [...r.runners, s];
    return { ...r, runners };
}

// Hits join their run's group, new runs go last. A changed group is a new
// object, so the page redraws only the runs that changed.
function onHits(r: LogSearchResults, ev: HitsEvent): LogSearchResults {
    const runs = [...r.runs];
    const at = new Map(runs.map((g, i) => [g.runId, i]));
    for (const h of ev.hits) {
        const hit = { line: h.line, before: h.before, after: h.after };
        const i = at.get(h.runId);
        if (i === undefined) {
            at.set(h.runId, runs.length);
            const { runId, taskId, taskName, runnerId, taskCounter, startedAt } = h;
            runs.push({
                runId,
                taskId,
                taskName,
                runnerId,
                taskCounter,
                startedAt,
                sources: [ev.source],
                hits: [hit],
            });
            continue;
        }
        const g: LogSearchRun = runs[i];
        // A later page can bring a line again: its run's stored log is
        // read from where the page before stopped.
        if (g.hits.some((x) => x.line.n === h.line.n)) continue;
        runs[i] = {
            ...g,
            sources: g.sources.includes(ev.source) ? g.sources : [...g.sources, ev.source],
            hits: [...g.hits, hit],
        };
    }
    return { ...r, runs, hitCount: runs.reduce((n, g) => n + g.hits.length, 0) };
}

function reduce(r: LogSearchResults, event: string, data: string): LogSearchResults {
    switch (event) {
        case "source":
            return onSource(r, JSON.parse(data) as LogSearchSource);
        case "hits":
            return onHits(r, JSON.parse(data) as HitsEvent);
        case "done": {
            const d = JSON.parse(data) as { truncated: boolean; elapsedMs: number; next?: string };
            const end = { ...r, status: "done" as const, truncated: d.truncated, next: d.next };
            // A later page keeps the first page's time.
            return r.loadingMore
                ? { ...end, loadingMore: false }
                : { ...end, elapsedMs: d.elapsedMs };
        }
        default:
            return r;
    }
}

/** Splits complete SSE frames off buf; returns them and what is left. */
function takeFrames(buf: string): [frames: { event: string; data: string }[], rest: string] {
    const parts = buf.split("\n\n");
    const rest = parts.pop() ?? "";
    const frames = parts.map((frame) => {
        let event = "message";
        const data: string[] = [];
        for (const line of frame.split("\n")) {
            if (line.startsWith("event:")) event = line.slice(6).trim();
            else if (line.startsWith("data:")) data.push(line.slice(5).trimStart());
        }
        return { event, data: data.join("\n") };
    });
    return [frames.filter((f) => f.data), rest];
}

// Why the station refused the search, fit to show.
async function refusal(res: Response): Promise<string> {
    const text = (await res.text().catch(() => "")).trim();
    let why = text;
    try {
        why = (JSON.parse(text) as { error?: string }).error ?? text;
    } catch {
        // Not JSON (the stream limiter answers in plain text).
    }
    if (!why) return `The search failed (${String(res.status)}).`;
    // The station's messages start lowercase, Go style.
    return why.charAt(0).toUpperCase() + why.slice(1);
}

function searchUrl(orgId: string, f: OrgLogSearchFilters, now: number, after?: string): string {
    const sp = searchParams(f);
    if (after) sp.set("after", after);
    const back = RANGE_MS[f.range];
    const from = back !== undefined ? now - back : f.from;
    if (from !== undefined) sp.set("from", String(from));
    if (f.range === "custom" && f.to !== undefined) sp.set("to", String(f.to));
    return `/api/v1/orgs/${encodeURIComponent(orgId)}/logs/search?${sp.toString()}`;
}

/**
 * Runs a search, reporting its results through onChange as they stream in.
 * One that ends with nothing found runs once more with its terms' ends
 * opened (widenQuery), its results marked as widened. Returns the function
 * that closes it; call it on teardown.
 */
export function startLogSearch(
    orgId: string,
    f: OrgLogSearchFilters,
    onChange: (r: LogSearchResults) => void,
): () => void {
    let close = runSearch(orgId, f, (r) => {
        const to = r.status === "done" && !r.truncated && r.hitCount === 0 ? widenQuery(f.q) : null;
        if (!to) {
            onChange(r);
            return;
        }
        // Straight on to the wider search, without showing "No matches".
        const widened = { from: f.q, to };
        close = runSearch(orgId, { ...f, q: to }, (w) => onChange({ ...w, widened }));
    });
    return () => close();
}

/**
 * Loads the next page of a finished search's stored-log matches
 * (results.next) and adds them to its results. Returns the function that
 * closes it.
 */
export function moreLogSearch(
    orgId: string,
    f: OrgLogSearchFilters,
    results: LogSearchResults,
    onChange: (r: LogSearchResults) => void,
): () => void {
    const q = results.widened?.to ?? f.q;
    return runSearch(orgId, { ...f, q }, onChange, results);
}

function runSearch(
    orgId: string,
    f: OrgLogSearchFilters,
    onChange: (r: LogSearchResults) => void,
    // The results a later page adds to.
    more?: LogSearchResults,
): () => void {
    const abort = new AbortController();
    let r: LogSearchResults = more
        ? { ...more, loadingMore: true, next: undefined }
        : { ...idleLogSearch, status: "searching" };
    const after = more?.next;
    const emit = (next: LogSearchResults) => {
        r = next;
        if (!abort.signal.aborted) onChange(r);
    };
    emit(r);

    async function run() {
        const res = await fetch(searchUrl(orgId, f, Date.now(), after), {
            credentials: "include",
            headers: { Accept: "text/event-stream" },
            signal: abort.signal,
        });
        if (!res.ok || !res.body) {
            if (res.status === 401 && handleAuthRedirect(401)) return;
            const error = await refusal(res);
            emit({
                ...r,
                status: "failed",
                loadingMore: false,
                error,
                invalid: res.status === 422,
            });
            return;
        }
        const reader = res.body.pipeThrough(new TextDecoderStream()).getReader();
        let buf = "";
        for (;;) {
            const { value, done } = await reader.read();
            if (done) break;
            const [frames, rest] = takeFrames(buf + value);
            buf = rest;
            for (const fr of frames) emit(reduce(r, fr.event, fr.data));
        }
        if (r.status === "searching" || r.loadingMore) {
            emit({
                ...r,
                status: "failed",
                loadingMore: false,
                error: "The connection closed before the search finished.",
            });
        }
    }

    run().catch((err: unknown) => {
        if (abort.signal.aborted) return;
        console.error("log search failed", err);
        emit({
            ...r,
            status: "failed",
            loadingMore: false,
            error: "Lost the connection to the station.",
        });
    });
    return () => abort.abort();
}
