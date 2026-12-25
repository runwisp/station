import { envProblem } from "./env-rows.js";
import { failuresProblem } from "./failures.js";
import { paramProblem } from "./param-edit.js";
import type { TaskEditFields } from "./task-detail-state.js";
import type { TaskSchedule } from "./types.js";

// The task settings that are a whole number, and the least each may be.

type CountKey =
    | "concurrencyLimit"
    | "maxQueueSize"
    | "maxRetries"
    | "maxCatchUpRuns"
    | "retentionRuns"
    | "instances";

const COUNTS: Record<CountKey, { label: string; min: number }> = {
    concurrencyLimit: { label: "Max concurrent runs", min: 0 },
    maxQueueSize: { label: "Max queue size", min: 0 },
    maxRetries: { label: "Max retries", min: 0 },
    maxCatchUpRuns: { label: "Max catch-up runs", min: 1 },
    retentionRuns: { label: "Max runs", min: 1 },
    instances: { label: "Instances", min: 1 },
};

/** Why value can't be key's, if it can't; unset is fine. */
export function countError(key: CountKey, value: number | null | undefined): string | undefined {
    const { min } = COUNTS[key];
    return value == null || (Number.isSafeInteger(value) && value >= min)
        ? undefined
        : `Enter a whole number, ${min} or more`;
}

/** The first setting that can't be saved, as one line; null when there is none. The script has its own check. */
export function formProblem(form: TaskEditFields, schedules: TaskSchedule[]): string | null {
    const count = (Object.keys(COUNTS) as CountKey[]).find((k) => countError(k, form[k]));
    return (
        paramProblem(form, schedules) ||
        failuresProblem(form.failures) ||
        (count ? `${COUNTS[count].label}: ${countError(count, form[count])}` : null) ||
        envProblem(form.envRows ?? [])
    );
}
