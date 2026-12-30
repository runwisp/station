import type { LogEvent, LogSlice } from "@runwisp/ui/log-console/types.js";

// Only the end of the log explains a failure; lines further up are ignored
// even if a fetch for an earlier window delivers them.
const TAIL_WINDOW = 20;
const ERR_PREFIX = "[ERR] ";
// Ahead of an output line that starts like one of the others.
const OUT_PREFIX = /^\[OUT\] (?=(\[OUT\] )*(\[ERR\]|(\[[^\]]{19,}\] )?\[SYSTEM\]))/;
// The runner's own notes; the run header already says the same in words.
const SYSTEM_PREFIX = "[SYSTEM]";
// eslint-disable-next-line no-control-regex -- matching ANSI escapes is the point
const ANSI = /\x1b\[[0-9;?]*[A-Za-z]/g;

interface TailLine {
    n: number;
    text: string;
}

/**
 * RunTail watches the log lines a run page receives and keeps the last
 * stderr line (and the last line of any stream), so a failed run can quote
 * what went wrong instead of "the console output usually explains why".
 */
export class RunTail {
    private err: TailLine | null = null;
    private any: TailLine | null = null;
    private end = 0;

    note(result: LogSlice | LogEvent | undefined | null): void {
        if (!result) return;
        const event = "sizeLines" in result ? (result as LogEvent) : null;
        const lines = event ? event.lines : (result as LogSlice);
        const size = event?.sizeLines;
        for (const [key, raw] of Object.entries(lines)) {
            const n = Number(key);
            this.end = Math.max(this.end, n + 1, size ?? 0);
            if (size != null && n < size - TAIL_WINDOW) continue;
            const text = String(raw).replace(ANSI, "").trim();
            if (!text || text.startsWith(SYSTEM_PREFIX)) continue;
            const isErr = text.startsWith(ERR_PREFIX);
            const line = { n, text: isErr ? text.slice(ERR_PREFIX.length).trim() : text.replace(OUT_PREFIX, "") };
            if (!line.text) continue;
            if (isErr && (!this.err || n > this.err.n)) this.err = line;
            if (!this.any || n > this.any.n) this.any = line;
        }
    }

    /**
     * The line that best explains a failure: last stderr, else last output.
     * Null while the whole log fits on screen, where quoting would repeat it.
     */
    get last(): string | null {
        if (this.end <= TAIL_WINDOW) return null;
        return (this.err ?? this.any)?.text ?? null;
    }

    reset(): void {
        this.err = null;
        this.any = null;
        this.end = 0;
    }
}
