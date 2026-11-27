// The task `failures` list (runwisp.toml grammar, see the daemon's
// model.ParseFailures) as form state. Tokens: an end reason, an exit code or
// range "lo-hi", or "output:<regex>"; either all bare (replace the default) or
// all +/- (adjust it). `failed` means "any non-zero exit"; exit ranges only
// matter without it; output patterns fail a run even on exit 0.

/** Mirrors the daemon's model.DefaultFailureTokens. */
export const DEFAULT_FAILURES = [
    "failed",
    "timeout",
    "crashed",
    "log_overflow",
    "start_failed",
    "unhealthy",
    "missed",
] as const;

export interface FailureReason {
    value: string;
    label: string;
    description: string;
    /** Only shown for this kind; the other kind can't end that way. */
    only?: "task" | "service";
}

/** Every reason except `failed`, which the exit-code choice owns. */
export const FAILURE_REASONS: FailureReason[] = [
    { value: "timeout", label: "Timed out", description: "Ran past its time limit." },
    { value: "crashed", label: "Crashed", description: "The process died unexpectedly." },
    {
        value: "start_failed",
        label: "Couldn't start",
        description: "The command failed to launch.",
    },
    {
        value: "log_overflow",
        label: "Log limit hit",
        description: "Killed for passing the log size cap.",
    },
    {
        value: "unhealthy",
        label: "Health check failed",
        description: "Stopped by its health check.",
        only: "service",
    },
    {
        value: "missed",
        label: "Missed its schedule",
        description: "The runner was down when it was due.",
        only: "task",
    },
    { value: "stopped", label: "Stopped by hand", description: "Someone pressed Stop." },
    {
        value: "daemon_stopped",
        label: "Runner shut down",
        description: "The runner stopped mid-run.",
    },
    {
        value: "skipped",
        label: "Skipped",
        description: "Skipped by the concurrency limit.",
        only: "task",
    },
    {
        value: "queue_full",
        label: "Queue full",
        description: "Dropped because the queue was full.",
        only: "task",
    },
    {
        value: "dst_skipped",
        label: "Skipped by a clock change",
        description: "Its time came round twice when the clocks went back.",
        only: "task",
    },
];

export type ExitRule = "any" | "codes" | "ignore";

export interface FailureRules {
    /** Checked reasons, never `failed`. */
    reasons: string[];
    exit: ExitRule;
    /** Exit codes as typed, e.g. "1, 3-5". */
    codes: string;
    /** Output regexes, one per row (blank rows are dropped on save). */
    patterns: string[];
}

const OUTPUT = "output:";
const isDelta = (t: string) => t[0] === "+" || t[0] === "-";

/** Resolves a token list (bare or delta) against the built-in default. */
export function parseFailures(tokens: readonly string[]): FailureRules {
    const list = tokens.map((t) => t.trim()).filter(Boolean);
    const delta = list.length === 0 || isDelta(list[0]);
    const reasons = new Set<string>(delta ? DEFAULT_FAILURES : []);
    let codes: string[] = [];
    let patterns: string[] = [];
    for (const raw of list) {
        const drop = raw[0] === "-";
        const tok = isDelta(raw) ? raw.slice(1).trim() : raw;
        const add = <T>(xs: T[], x: T) => (drop ? xs.filter((y) => y !== x) : [...xs, x]);
        if (tok.startsWith(OUTPUT)) patterns = add(patterns, tok.slice(OUTPUT.length));
        else if (/^\d/.test(tok)) codes = add(codes, tok);
        else if (drop) reasons.delete(tok);
        else reasons.add(tok);
    }
    const any = reasons.delete("failed");
    return {
        reasons: [...reasons],
        exit: any ? "any" : codes.length ? "codes" : "ignore",
        codes: codes.join(", "),
        patterns,
    };
}

export const splitCodes = (codes: string) => codes.split(/[\s,]+/).filter(Boolean);

/** The first exit-code token the daemon would reject, if any. */
export function invalidCode(codes: string): string | undefined {
    return splitCodes(codes).find((c) => {
        const m = /^(\d+)(?:-(\d+))?$/.exec(c);
        if (!m) return true;
        const lo = Number(m[1]);
        const hi = Number(m[2] ?? m[1]);
        return lo < 1 || hi > 255 || lo > hi;
    });
}

/** Form state back to an absolute token list. */
export function serializeFailures(rules: FailureRules): string[] {
    const tokens = [
        ...(rules.exit === "any" ? ["failed"] : []),
        ...(rules.exit === "codes" ? splitCodes(rules.codes) : []),
        ...rules.reasons.filter((r) => r !== "failed"),
        ...rules.patterns
            .map((p) => p.trim())
            .filter(Boolean)
            .map((p) => OUTPUT + p),
    ];
    // An empty list means "use the default", so "nothing fails" is spelled as
    // dropping every default reason.
    return tokens.length ? tokens : DEFAULT_FAILURES.map((r) => `-${r}`);
}
