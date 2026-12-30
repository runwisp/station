import { formatTomlValue } from "@runwisp/station-ui/components/tasks/overrides.js";

// A task change's diff: each field's value as lines of text, compared line by
// line. A field added to the API later needs nothing here.

export interface DiffLine {
    op: "+" | "-" | " " | "gap";
    text: string;
}

/** A value as YAML-like lines, keys sorted, so equal values read the same. */
function tree(value: unknown): string[] {
    if (Array.isArray(value))
        return value.flatMap((v) => tree(v).map((l, i) => (i === 0 ? "- " : "  ") + l));
    if (value === null || typeof value !== "object") return String(value).split("\n");
    return Object.entries(value)
        .filter(([, v]) => v !== null && v !== undefined)
        .sort(([a], [b]) => (a < b ? -1 : 1))
        .flatMap(([k, v]) => {
            const lines = tree(v);
            if (lines.length === 0) return [];
            return lines.length === 1 && typeof v !== "object"
                ? [`${k}: ${lines[0]}`]
                : [`${k}:`, ...lines.map((l) => `  ${l}`)];
        });
}

type Schedule = { cron: string; timezone?: string; enabled?: boolean };

/** A field's value as text lines; none when it isn't set. */
export function valueLines(field: string, value: unknown): string[] {
    if (value === null || value === undefined || value === "") return [];
    if (field === "triggers")
        return (value as { targetTaskId: string; targetName: string; condition: string }[]).map(
            (t) => `${t.targetName || t.targetTaskId} (${t.condition})`,
        );
    if (field === "schedules")
        return (value as Schedule[]).flatMap(({ cron, timezone, enabled, ...rest }) => [
            `${cron}${timezone ? ` (${timezone})` : ""}${enabled === false ? " paused" : ""}`,
            ...tree(rest).map((l) => `  ${l}`),
        ]);
    return typeof value === "object"
        ? tree(value)
        : (formatTomlValue(field, value) ?? "").split("\n");
}

const as = (op: DiffLine["op"]) => (text: string) => ({ op, text });

/** Compares a and b line by line. */
export function diffLines(a: string[], b: string[]): DiffLine[] {
    const shorter = Math.min(a.length, b.length);
    let start = 0;
    while (start < shorter && a[start] === b[start]) start++;
    let end = 0;
    while (end < shorter - start && a.at(-1 - end) === b.at(-1 - end)) end++;
    return [
        ...a.slice(0, start).map(as(" ")),
        ...pairLines(a.slice(start, a.length - end), b.slice(start, b.length - end)),
        ...a.slice(a.length - end).map(as(" ")),
    ];
}

/** At [i * (b.length + 1) + j]: how many lines a from i on shares with b from j on. */
function commonLengths(a: string[], b: string[]): Uint32Array {
    const w = b.length + 1;
    const out = new Uint32Array((a.length + 1) * w);
    for (let i = a.length - 1; i >= 0; i--)
        for (let j = b.length - 1; j >= 0; j--)
            out[i * w + j] =
                a[i] === b[j]
                    ? out[(i + 1) * w + j + 1] + 1
                    : Math.max(out[(i + 1) * w + j], out[i * w + j + 1]);
    return out;
}

/** The diff of a and b by their longest common subsequence. */
function pairLines(a: string[], b: string[]): DiffLine[] {
    // ponytail: quadratic table; past ~2000 changed lines each way it shows
    // all of the old, then all of the new. Myers' algorithm if that matters.
    if (a.length * b.length > 4_000_000) return [...a.map(as("-")), ...b.map(as("+"))];
    const w = b.length + 1;
    const common = commonLengths(a, b);
    const out: DiffLine[] = [];
    let i = 0;
    let j = 0;
    while (i < a.length && j < b.length) {
        if (a[i] === b[j]) {
            out.push({ op: " ", text: a[i++] });
            j++;
        } else if (common[(i + 1) * w + j] >= common[i * w + j + 1]) {
            out.push({ op: "-", text: a[i++] });
        } else {
            out.push({ op: "+", text: b[j++] });
        }
    }
    return [...out, ...a.slice(i).map(as("-")), ...b.slice(j).map(as("+"))];
}

/** Folds the unchanged lines more than context lines away from a change. */
export function foldDiff(lines: DiffLine[], context = 3): DiffLine[] {
    const near = new Set<number>();
    lines.forEach((l, i) => {
        if (l.op !== " ") for (let k = i - context; k <= i + context; k++) near.add(k);
    });
    const out: DiffLine[] = [];
    for (let i = 0; i < lines.length; i++) {
        if (near.has(i)) {
            out.push(lines[i]);
            continue;
        }
        let n = 1;
        while (i + n < lines.length && !near.has(i + n)) n++;
        // A fold of one line would take as much room as the line.
        out.push(n === 1 ? lines[i] : { op: "gap", text: `${n} unchanged lines` });
        i += n - 1;
    }
    return out;
}
