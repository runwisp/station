import { untrack } from "svelte";
import type { FieldValues } from "./runner-edits.js";
import type { TaskEditFields } from "./task-detail-state.js";
import type { RunnerScope, TaskSchedule } from "./types.js";

/**
 * Keeps the task page's form and its runners' drafts in step, on a task on
 * several runners: the form shows the runner on screen with its unsaved
 * edits, and each change made in it goes to every picked runner. Call
 * during component init, after the effect that loads the form; show() puts
 * the runner's drafts in the form once it is loaded.
 */
export function syncRunnerForm(o: {
    scope: () => RunnerScope | undefined;
    runnerId: () => string;
    form: () => TaskEditFields;
    schedules: () => TaskSchedule[];
    set: (form: TaskEditFields, schedules: TaskSchedule[]) => void;
}) {
    // The runner the form shows the drafts of; until then a change in the
    // form is the load's, not the user's.
    let shown = "";
    const values = () =>
        ({
            ...$state.snapshot(o.form()),
            schedules: $state.snapshot(o.schedules()),
        }) as FieldValues;

    $effect(() => {
        const v = values();
        untrack(() => {
            const scope = o.scope();
            if (scope && shown === o.runnerId()) scope.drafts.apply(scope.selected, shown, v);
        });
    });

    return {
        /**
         * Puts the runner's drafts in the form. The first time, edits already
         * in it (typed before the runners loaded) are kept for this runner.
         */
        show(keepEdits: boolean) {
            const scope = o.scope();
            const id = o.runnerId();
            if (!scope?.drafts.has(id)) return;
            if (keepEdits && shown === "") scope.drafts.apply([id], id, values());
            const { schedules, ...form } = scope.drafts.form(id);
            o.set(form, schedules);
            shown = id;
        },
    };
}
