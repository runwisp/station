import { apiClient } from "#lib/api/client.js";
import { readArchiveText } from "#lib/log-archive.js";
import { LogState } from "#lib/log-state.js";
import { streamWhileShown } from "#lib/stream-while-shown.js";
import type { FetchLogsFn, LogEvent, LogSlice } from "@runwisp/ui";
import type { StreamStatusState } from "@runwisp/station-ui";

export { downloadArchive } from "#lib/log-archive.js";

const STREAM_RETRY_BASE_MS = 1000;
const STREAM_RETRY_MAX_MS = 30_000;
const STREAM_MAX_RETRIES = 10;

// Tail window requested when connecting with no lines seen yet. The server
// answers with the last TAIL_LINES lines; scrolling up pages older history
// in on demand via the REST range endpoint.
const TAIL_LINES = 1000;

interface SseLine {
    n: number;
    ts?: number;
    stream: string;
    text: string;
    continued?: boolean;
    truncated?: boolean;
}

interface SseFrame {
    runId: string;
    lines: SseLine[];
    final: boolean;
}

/**
 * The named `event: status` frame the server interleaves with the log
 * `data:` frames (see apps/backend/internal/services/api/sse/handler.go).
 * It always tells the dashboard what the stream is doing so we never show a
 * silent, empty console again. The state enum is single-sourced in station-ui
 * so the banner and this client can never drift.
 */
interface StreamStatusFrame {
    runId: string;
    state: StreamStatusState;
    detail?: string;
    ts: number;
}

const LOOKS_PREFIXED = /^(\[OUT\] )*(\[ERR\] |(\[[^\]]{19,}\] )?\[SYSTEM\] )/;

/**
 * Mirror of the daemon's logutil.FormatLine (sans trailing newline) so live
 * lines render identically to the archived log file:
 *   - stdout: text as-is, after "[OUT] " when it would read as another stream's
 *   - stderr: "[ERR] " prefix
 *   - anything else (system, custom): "[" + uppercase(stream) + "] " prefix
 */
function formatLine(stream: string, text: string): string {
    if (stream === "stdout") return LOOKS_PREFIXED.test(text) ? `[OUT] ${text}` : text;
    if (stream === "stderr") return `[ERR] ${text}`;
    return `[${stream.toUpperCase()}] ${text}`;
}

// liveLine is formatLine for a line the runner sent, marking one it cut off
// to fit its message size (the stored log keeps all of it).
function liveLine(line: { stream: string; text: string; truncated?: boolean }): string {
    const text = formatLine(line.stream, line.text);
    return line.truncated ? `${text} [cut off]` : text;
}

/** Adds lines the runner sent to the state; returns them formatted. */
function addLines(state: LogState, lines: Pick<SseLine, "n" | "stream" | "text" | "truncated">[]) {
    const slice: LogSlice = {};
    for (const line of lines) {
        slice[line.n] = liveLine(line);
        state.add(line.n, slice[line.n]);
    }
    return slice;
}

interface LogStreamCallbacks {
    onNewLines?: (slice: LogEvent) => void;
    onData?: (frame: { lineCount: number; final: boolean }) => void;
    onFinished?: () => void;
    onReset?: () => void;
    /**
     * Surfaced for every named `status` SSE frame so the UI can explain what
     * the stream is currently waiting on (waiting-for-daemon, live, etc.).
     */
    onStatus?: (frame: StreamStatusFrame) => void;
    /**
     * Fired when the transport gives up: a network/non-2xx error after the
     * retry budget is exhausted, or the stream ending without a `terminal`
     * status while the run is still considered active. `lastState` is
     * the last status the server reported, so the UI can say *why* the live
     * view is unavailable. `canRetry` is true when retry() will reconnect.
     */
    onStreamFailed?: (info: { lastState: StreamStatusState | null; canRetry: boolean }) => void;
    isStillActive?: () => boolean;
}

interface StreamTarget {
    orgId: string;
    runnerId: string;
    runId: string;
}

class LogStreamManager {
    private es: EventSource | null = null;
    private retryCount = 0;
    private retryTimer: ReturnType<typeof setTimeout> | null = null;
    private currentKey: string | null = null;
    private currentTarget: StreamTarget | null = null;
    private unwatch: (() => void) | null = null;
    /** Last status the server reported on the current connection, surfaced
     * to the UI when the stream gives up so it can say *why*. */
    private lastState: StreamStatusState | null = null;
    /** True once the server told us the run is terminal (a clean end), so a
     * subsequent stream close is not a failure. */
    private sawTerminal = false;

    constructor(
        private state: LogState,
        private setTarget: (t: StreamTarget) => void,
        private callbacks: LogStreamCallbacks = {},
    ) {}

    private isStopped(): boolean {
        return this.currentKey === null;
    }

    start(orgId: string, runnerId: string, runId: string) {
        const key = `${orgId}/${runnerId}/${runId}`;
        if (this.currentKey === key) return;
        this.stop();
        this.currentKey = key;
        this.currentTarget = { orgId, runnerId, runId };
        this.setTarget({ orgId, runnerId, runId });
        this.state.reset();
        this.callbacks.onReset?.();
        this.retryCount = 0;
        this.lastState = null;
        this.sawTerminal = false;
        this.connect(orgId, runnerId, runId);
        this.unwatch = streamWhileShown(
            () => this.retry(),
            () => this.disconnect(),
            "keep",
        );
    }

    stop() {
        this.unwatch?.();
        this.unwatch = null;
        this.currentKey = null;
        // retry() must not reopen a stream that was stopped on purpose (the
        // run ended, or the page moved to another run).
        this.currentTarget = null;
        this.disconnect();
    }

    private disconnect() {
        if (this.retryTimer) clearTimeout(this.retryTimer);
        this.retryTimer = null;
        this.es?.close();
        this.es = null;
    }

    /**
     * Reconnect the current target after a transport failure without tearing
     * down page state. The console keeps its lines and the stream resumes from
     * the highest line seen. No-op if there is no active target. Returns true
     * if a reconnect was kicked off.
     */
    retry(): boolean {
        const t = this.currentTarget;
        if (!t) return false;
        this.disconnect();
        this.currentKey = `${t.orgId}/${t.runnerId}/${t.runId}`;
        this.retryCount = 0;
        this.sawTerminal = false;
        this.connect(t.orgId, t.runnerId, t.runId);
        return true;
    }

    private connect(orgId: string, runnerId: string, runId: string) {
        // Resume from the line after the highest one seen; absolute line
        // numbers make any replay/live overlap idempotent in the LogCache.
        const fromLine = this.state.highestN >= 0 ? this.state.highestN + 1 : -TAIL_LINES;
        const url = `/api/v1/orgs/${encodeURIComponent(orgId)}/runners/${encodeURIComponent(runnerId)}/runs/${encodeURIComponent(runId)}/logs/stream?fromLine=${String(fromLine)}`;
        const es = new EventSource(url, { withCredentials: true });
        this.es = es;

        es.onmessage = (ev) => {
            let frame: SseFrame;
            try {
                frame = JSON.parse(ev.data) as SseFrame;
            } catch (err) {
                console.error("log stream: invalid frame", err);
                return;
            }
            this.retryCount = 0;
            // The keepalive heartbeat (no lines, not final) exists only to
            // defeat proxy idle timeouts; drop it.
            if (frame.lines.length === 0 && !frame.final) return;

            const slice = addLines(this.state, frame.lines);
            if (frame.final) {
                this.state.finished = true;
            }
            this.callbacks.onData?.({ lineCount: frame.lines.length, final: frame.final });
            this.callbacks.onNewLines?.(this.state.event(slice));
            if (frame.final) {
                this.sawTerminal = true;
                this.stop();
                this.callbacks.onFinished?.();
            }
        };

        // Named `status` frames ride a separate event name so they never reach
        // onmessage. Track the last state and forward it to the UI.
        es.addEventListener("status", (ev) => {
            this.retryCount = 0;
            let frame: StreamStatusFrame;
            try {
                frame = JSON.parse((ev as MessageEvent).data) as StreamStatusFrame;
            } catch (err) {
                console.error("log stream: invalid status frame", err);
                return;
            }
            this.lastState = frame.state;
            if (frame.state === "terminal") this.sawTerminal = true;
            this.callbacks.onStatus?.(frame);
        });

        es.onerror = () => {
            // EventSource auto-reconnects with the SAME URL; we override so
            // the reconnect resumes from highestN + 1 instead of re-replaying
            // the original window. Close and reschedule manually with backoff.
            es.close();
            this.es = null;
            if (this.isStopped()) return;
            // A terminal status (or a final log frame) is a clean end: the
            // server closed the stream on purpose, not a transport failure.
            if (this.sawTerminal) return;

            const stillActive = this.callbacks.isStillActive?.() ?? true;
            if (stillActive && this.retryCount < STREAM_MAX_RETRIES) {
                const delay = Math.min(
                    STREAM_RETRY_BASE_MS * Math.pow(2, this.retryCount),
                    STREAM_RETRY_MAX_MS,
                );
                this.retryCount++;
                this.retryTimer = setTimeout(() => {
                    this.retryTimer = null;
                    if (this.isStopped()) return;
                    if (this.callbacks.isStillActive?.() ?? true) {
                        this.connect(orgId, runnerId, runId);
                    }
                }, delay);
                return;
            }
            // Out of retries (or the caller declared the run inactive while a
            // transport error fired): surface the failure with the last server
            // state so the UI can explain it and offer a manual retry.
            this.callbacks.onStreamFailed?.({
                lastState: this.lastState,
                canRetry: this.currentTarget !== null,
            });
        };
    }
}

// Plain-language reason for the strip when the live stream gives up,
// derived from the last state the server reported.
export function streamFailureText(last: StreamStatusState | null): string {
    switch (last) {
        case "replay-timeout":
            return "The runner did not return the existing logs in time.";
        case "replay-error":
            return "The runner returned an error while replaying logs.";
        case "runner-offline":
            return "The log is kept on the runner that ran this, which is offline. It loads once the runner reconnects.";
        case "waiting-for-daemon":
            return "Lost the connection before the runner sent any output.";
        case "live":
            return "The live connection dropped.";
        default:
            return "Lost the connection to the log stream.";
    }
}

export function createRunLogStreaming(callbacks: LogStreamCallbacks) {
    const state = new LogState();
    let target: StreamTarget | null = null;
    const manager = new LogStreamManager(
        state,
        (t) => {
            target = t;
        },
        callbacks,
    );

    // fetchLogs drives scroll-up paging. Cache-first against the mirror;
    // genuinely missing ranges go to the REST range endpoint (which the
    // daemon answers from its local log index).
    const fetchLogs: FetchLogsFn = async (from, to) => {
        const fromLine = Math.max(0, from);
        if (state.isRangeComplete(fromLine, to)) {
            return state.event(state.sliceRange(fromLine, to));
        }
        const t = target;
        if (!t) return undefined;
        const limit = Math.max(1, to - fromLine + 1);
        const res = await apiClient.GET(
            "/api/v1/orgs/{orgId}/runners/{runnerId}/runs/{runId}/logs",
            {
                params: {
                    path: {
                        orgId: t.orgId,
                        runnerId: t.runnerId,
                        runId: t.runId,
                    },
                    query: { fromLine, limit },
                },
            },
        );
        // Errors (runner offline → 409, no reply → 504): nothing to merge; the fetcher
        // logs and retries on the next viewport change. A page of a run the
        // viewer has left is dropped too.
        if (res.error || !res.data || target !== t) return undefined;

        const lines = res.data.lines ?? [];
        addLines(state, lines);
        // Rotated-away guard: when the daemon no longer has the start of the
        // requested range, raise firstAvailableLine so the LogCache treats
        // the gap as complete and the fetcher stops re-requesting it.
        if (lines.length === 0) {
            state.firstAvailable = Math.max(state.firstAvailable, to + 1);
        } else if (lines[0].n > fromLine) {
            state.firstAvailable = Math.max(state.firstAvailable, lines[0].n);
        }
        if (res.data.final) {
            state.finished = true;
        }
        return state.event(state.sliceRange(fromLine, to));
    };

    // loadArchive loads a terminal run's whole log. /logs/parts lists
    // signed URLs for what storage holds: the archive, or the chunks a
    // streamed run uploaded before its runner went away. Each part is its own
    // gzip file; concatenated they are the log (lines already stream-prefixed),
    // starting at absolute line firstLine: the runner may have rotated the
    // lines before it away. A 404 means storage holds nothing (the
    // log stays on the runner, or never got uploaded), so the tail is
    // fetched from the runner and scroll-up pages the rest via fetchLogs.
    async function loadArchive(orgId: string, runnerId: string, runId: string): Promise<void> {
        const t: StreamTarget = { orgId, runnerId, runId };
        target = t;
        state.reset();
        callbacks.onReset?.();
        try {
            await loadArchiveOf(t);
        } catch (err) {
            if (target === t) throw err; // a failure for a run the viewer left is moot
        }
    }

    // Every await is followed by a target check: the viewer may have moved to
    // another run, whose console these lines must not reach.
    async function loadArchiveOf(path: StreamTarget): Promise<void> {
        const parts = await apiClient.GET(
            "/api/v1/orgs/{orgId}/runners/{runnerId}/runs/{runId}/logs/parts",
            { params: { path } },
        );
        if (target !== path) return;
        if (parts.response.status === 404) {
            await loadFromRunner(path);
            return;
        }
        if (parts.error || !parts.data) {
            throw new Error(`logs/parts failed: ${parts.response.status}`);
        }
        let text = "";
        for (const url of parts.data.parts ?? []) {
            // fsblob URLs are origin-relative to the API, like the old 302.
            const res = await fetch(url);
            if (!res.ok) throw new Error(`log part fetch failed: ${res.status}`);
            text += await readArchiveText(res);
            if (target !== path) return;
        }
        state.finished = true;
        const rows = text.split("\n");
        // Drop the trailing empty element from the final newline.
        if (rows.length > 0 && rows[rows.length - 1] === "") rows.pop();
        const slice: LogSlice = {};
        const first = parts.data.firstLine ?? 0;
        if (first > 0) state.firstAvailable = Math.max(state.firstAvailable, first);
        for (let i = 0; i < rows.length; i++) {
            state.add(first + i, rows[i]);
            slice[first + i] = rows[i];
        }
        callbacks.onNewLines?.(state.event(slice));
        callbacks.onFinished?.();
    }

    async function loadFromRunner(path: StreamTarget): Promise<void> {
        const res = await apiClient.GET(
            "/api/v1/orgs/{orgId}/runners/{runnerId}/runs/{runId}/logs",
            { params: { path, query: { fromLine: -TAIL_LINES, limit: TAIL_LINES } } },
        );
        if (target !== path) return;
        if (res.response.status === 504) {
            callbacks.onStreamFailed?.({ lastState: "replay-timeout", canRetry: false });
            return;
        }
        if (res.response.status === 409) {
            callbacks.onStreamFailed?.({ lastState: "runner-offline", canRetry: false });
            return;
        }
        if (res.error || !res.data) {
            throw new Error(`logs failed: ${res.response.status}`);
        }
        const slice = addLines(state, res.data.lines ?? []);
        state.finished = true;
        callbacks.onNewLines?.(state.event(slice));
        callbacks.onFinished?.();
    }

    return {
        manager,
        fetchLogs,
        loadArchive,
        reset() {
            target = null;
            state.reset();
        },
    };
}
