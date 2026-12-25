// The task `failures` list (runwisp.toml grammar, see the daemon's
// model.ParseFailures) as form state. Tokens: an end reason, an exit code or
// range "lo-hi", or "output:<regex>"; either all bare (replace the default) or
// all +/- (adjust it). `failed` means "any non-zero exit"; exit ranges only
// matter without it; output patterns fail a run even on exit 0.

/** Mirrors the daemon's model.DefaultFailureTokens. */
const DEFAULT_FAILURES = [
    "failed",
    "timeout",
    "crashed",
    "log_overflow",
    "start_failed",
    "unhealthy",
    "out_of_memory",
    "missed",
] as const;

interface FailureReason {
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
        value: "out_of_memory",
        label: "Out of memory",
        description: "Killed for passing its memory limit.",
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

interface FailureRules {
    /** Checked reasons, never `failed`. */
    reasons: string[];
    exit: ExitRule;
    /** Exit codes as typed, e.g. "1, 3-5". */
    codes: string;
    /** Output regexes, one per row (blank rows are dropped on save). */
    patterns: string[];
}

const OUTPUT = "output:";
/** Stands for "only some codes fail" with none entered yet; failuresProblem holds back its save. */
const NO_CODES = "";
const isDelta = (t: string) => t[0] === "+" || t[0] === "-";

/**
 * Resolves a token list (bare or delta) against the built-in default. null
 * (no list) is the default itself; an empty list is nothing failing.
 */
export function parseFailures(tokens: readonly string[] | null | undefined): FailureRules {
    const list = (tokens ?? []).map((t) => t.trim()).filter(Boolean);
    const delta = tokens == null || (list.length > 0 && isDelta(list[0]));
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
        exit: any ? "any" : codes.length || tokens?.includes(NO_CODES) ? "codes" : "ignore",
        codes: codes.join(", "),
        patterns,
    };
}

const splitCodes = (codes: string) => codes.split(/[\s,]+/).filter(Boolean);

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

/** Why the exit codes can't be saved, if they can't. */
export function codesError(rules: FailureRules): string | undefined {
    if (rules.exit !== "codes") return undefined;
    if (!rules.codes.trim()) return "Enter the exit codes that fail";
    const bad = invalidCode(rules.codes);
    return bad && `"${bad}" isn't an exit code or range between 1 and 255`;
}

/** What makes a failures list one that can't be saved; null when nothing does. */
export function failuresProblem(tokens: readonly string[] | null | undefined): string | null {
    const error = codesError(parseFailures(tokens));
    return error ? `What counts as a failure: ${error}` : null;
}

/** Form state back to an absolute token list. */
export function serializeFailures(rules: FailureRules): string[] {
    const codes = splitCodes(rules.codes);
    return [
        ...(rules.exit === "any" ? ["failed"] : []),
        ...(rules.exit === "codes" ? (codes.length ? codes : [NO_CODES]) : []),
        ...rules.reasons.filter((r) => r !== "failed"),
        ...rules.patterns
            .map((p) => p.trim())
            .filter(Boolean)
            .map((p) => OUTPUT + p),
    ];
}
