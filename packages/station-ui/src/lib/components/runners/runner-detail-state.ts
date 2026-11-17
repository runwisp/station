import type { Runner } from "./types.js";

// Enable/Disable is a direct header action applied immediately from the
// last-persisted runner (see RunnerDetailPage.toggleRunnerEnabled), not a staged
// edit, so only the capacity limit lives in the editable Settings form. What a
// task does when the runner is full is the task's own concurrency behavior.
export type RunnerEditFields = Pick<Runner, "concurrencyLimit">;

export function pickRunnerEditFields(runner: Runner): RunnerEditFields {
    return {
        concurrencyLimit: runner.concurrencyLimit,
    };
}

export const createRunnerEditSnapshot = (form: RunnerEditFields): string => JSON.stringify(form);
