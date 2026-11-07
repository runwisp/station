import type { LogEvent, LogSlice } from "@runwisp/ui";

/**
 * Shared log state: a full mirror of every formatted line seen (live,
 * fetched, or archive-loaded) keyed by absolute line number, plus the
 * positions needed to build LogEvents and resume streams without replaying.
 * The mirror lets fetchLogs answer cache-first: the LogConsole's LogCache
 * prunes far-away lines, and re-fetching them over REST would fail (and
 * mis-flag history as rotated away) once a terminal daemon has dropped its
 * local copy.
 */
export class LogState {
    lines = new Map<number, string>();
    /** Highest absolute line number seen from any source. */
    highestN = -1;
    /** Raised when a range fetch reveals rotated-away history. */
    firstAvailable = 0;
    finished = false;

    reset() {
        this.lines = new Map();
        this.highestN = -1;
        this.firstAvailable = 0;
        this.finished = false;
    }

    add(n: number, formatted: string) {
        this.lines.set(n, formatted);
        if (n > this.highestN) this.highestN = n;
    }

    /** Mirrors LogCache.isRangeComplete clamping. */
    isRangeComplete(from: number, to: number): boolean {
        const max = this.highestN;
        if (max < 0) return false;
        const s = Math.max(this.firstAvailable, Math.min(max, from));
        const e = Math.max(s, Math.min(max, to));
        for (let n = s; n <= e; n++) {
            if (!this.lines.has(n)) return false;
        }
        return true;
    }

    sliceRange(from: number, to: number): LogSlice {
        const slice: LogSlice = {};
        const end = Math.min(to, this.highestN);
        for (let n = Math.max(0, from); n <= end; n++) {
            const line = this.lines.get(n);
            if (line !== undefined) slice[n] = line;
        }
        return slice;
    }

    event(lines: LogSlice): LogEvent {
        const ev: LogEvent = {
            lines,
            sizeLines: this.highestN + 1,
            finished: this.finished,
        };
        if (this.firstAvailable > 0) ev.firstAvailableLine = this.firstAvailable;
        return ev;
    }
}
