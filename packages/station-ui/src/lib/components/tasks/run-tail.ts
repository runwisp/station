import type { LogEvent, LogSlice } from "@runwisp/ui/log-console/types.js";

// Only the end of the log explains a failure; lines further up are ignored
// even if a fetch for an earlier window delivers them.
const TAIL_WINDOW = 20;
const ERR_PREFIX = "[ERR] ";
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

    note(result: LogSlice | LogEvent | undefined | null): void {
        if (!result) return;
        const event = "sizeLines" in result ? (result as LogEvent) : null;
        const lines = event ? event.lines : (result as LogSlice);
        const size = event?.sizeLines;
        for (const [key, raw] of Object.entries(lines)) {
            const n = Number(key);
            if (size != null && n < size - TAIL_WINDOW) continue;
            const text = String(raw).replace(ANSI, "").trim();
            if (!text) continue;
            const isErr = text.startsWith(ERR_PREFIX);
            const line = { n, text: isErr ? text.slice(ERR_PREFIX.length).trim() : text };
            if (!line.text) continue;
            if (isErr && (!this.err || n > this.err.n)) this.err = line;
            if (!this.any || n > this.any.n) this.any = line;
        }
    }

    /** The line that best explains a failure: last stderr, else last output. */
    get last(): string | null {
        return (this.err ?? this.any)?.text ?? null;
    }

    reset(): void {
        this.err = null;
        this.any = null;
    }
}
