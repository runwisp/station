import type { components } from "#lib/api/schema.js";
import { formatBytes, formatDuration } from "@runwisp/ui/utils/format.js";

type Schemas = components["schemas"];
export type Use = Schemas["UseDTO"];
export type UseLine = Schemas["UseLineDTO"];
export type UseRunner = Schemas["UseRunnerDTO"];
export type UseRun = Schemas["UseRunDTO"];
type Totals = Schemas["UseTotalsDTO"];
type Figures = Schemas["UseFiguresDTO"];

export type Metric = "cpu" | "memory" | "peak";

export const METRICS: { label: string; value: Metric }[] = [
    { label: "CPU time", value: "cpu" },
    { label: "RAM time", value: "memory" },
    { label: "Peak RAM", value: "peak" },
];

export const RANGES = [
    { label: "1h", value: 1, before: "hour" },
    { label: "24h", value: 24, before: "24 hours" },
    { label: "7d", value: 168, before: "7 days" },
    { label: "30d", value: 720, before: "30 days" },
    { label: "90d", value: 2160, before: "90 days" },
    { label: "1y", value: 8760, before: "year" },
] as const;
export type Hours = (typeof RANGES)[number]["value"];

/**
 * A metric's figures, all in one unit each: CPU time in ms, RAM time in KiB
 * times seconds, peak RAM in KiB.
 */
export const cells = (l: UseLine, m: Metric): number[] =>
    m === "cpu" ? l.cpuMs : m === "memory" ? l.memoryKibSeconds : l.peakMemoryKib;
export const totalOf = (t: Totals, m: Metric): number =>
    m === "cpu" ? t.cpuMs : m === "memory" ? t.memoryKibSeconds : t.peakMemoryKib;
export const runUse = (f: Figures, m: Metric): number =>
    m === "cpu" ? f.cpuMs : m === "memory" ? f.memoryKibSeconds : f.peakMemoryBytes / 1024;

/** What the machine could have used, per cell; nothing for a peak. */
export const capacity = (r: UseRunner, m: Metric): number =>
    m === "cpu" ? sum(r.coreSeconds) * 1000 : m === "memory" ? sum(r.memoryTotalKibSeconds) : 0;

export const sum = (values: readonly number[]): number => values.reduce((a, b) => a + b, 0);

/** "415h", "1h 12m", "820 GB·h", "2.4 GB". */
export function formatUse(value: number, m: Metric): string {
    if (m === "peak") return formatBytes(value * 1024);
    if (m === "memory") return formatBytes((value * 1024) / 3600) + "·h";
    if (value < 360_000_000) return formatDuration(Math.round(value));
    return Math.round(value / 3_600_000).toLocaleString("en") + "h";
}

/** A chart's top gridline: round in the unit it is written in. */
export function ceilUse(value: number, m: Metric): number {
    const second = m === "memory" ? 3600 : 1;
    const units =
        m === "cpu"
            ? [3_600_000, 60_000, 1000, 1]
            : [4, 3, 2, 1, 0].map((n) => (1024 ** n * second) / 1024);
    const unit = units.find((u) => value >= u) ?? units.at(-1)!;
    const scale = 10 ** Math.floor(Math.log10(Math.max(value / unit, 1)));
    const steps = [1, 1.5, 2, 3, 4, 5, 6, 8, 10];
    return (steps.find((s) => s * scale * unit >= value) ?? 10) * scale * unit;
}

/** How much more than before, 0.17 being 17%; undefined when it isn't known. */
export function change(now: number, before: number | undefined): number | undefined {
    if (before === undefined) return undefined;
    if (before === 0) return now === 0 ? 0 : Infinity;
    return now / before - 1;
}

export function formatChange(c: number | undefined): string {
    if (c === undefined) return "-";
    if (c === Infinity) return "new";
    if (Math.abs(c) < 0.05) return "same";
    if (c >= 9) return `▲ ${Math.round(c + 1)}×`;
    return `${c > 0 ? "▲" : "▼"} ${Math.round(Math.abs(c) * 100)}%`;
}

export function formatShare(part: number, whole: number): string {
    if (whole <= 0) return "-";
    const percent = (part / whole) * 100;
    return percent > 0 && percent < 1 ? "<1%" : `${Math.round(percent)}%`;
}

/** The median of each value and the ones around it, which one odd run doesn't move. */
export function rollingMedian(values: readonly number[], reach = 5): number[] {
    return values.map((_, i) => {
        const near = values.slice(Math.max(0, i - reach), i + reach + 1).sort((a, b) => a - b);
        const mid = near.length >> 1;
        return near.length % 2 ? near[mid]! : (near[mid - 1]! + near[mid]!) / 2;
    });
}

/** How many of edges' cells are over; the last one usually isn't. */
export const wholeCells = (u: Use): number => u.edges.filter((e) => e <= u.until).length - 1;
