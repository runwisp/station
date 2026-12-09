import { untrack } from "svelte";
import { canTask } from "#lib/auth/permissions.js";
import { fetchTaskCopies, type TaskCopies } from "#lib/task-detail.js";
import type { RunnerScope } from "@runwisp/station-ui";
import { startRuns } from "#lib/start-runs.js";
import { deleteTask } from "#lib/task-edit.js";

/**
 * The task page's copies of its task on every runner, loaded again for each
 * task the page shows. Construct it during component init.
 */
export class TaskCopiesState {
    value = $state<TaskCopies | null>(null);

    constructor(
        private readonly orgId: () => string | null | undefined,
        private readonly taskId: () => string | undefined,
    ) {
        $effect(() => {
            void taskId();
            untrack(() => {
                this.value = null;
                void this.load();
            });
        });
    }

    async load() {
        const orgId = this.orgId();
        const id = this.taskId();
        if (!orgId || !id) return;
        try {
            const res = await fetchTaskCopies(orgId, id);
            if (this.taskId() === id) this.value = res;
        } catch (err) {
            // No picker; the page shows this runner's copy.
            console.error("Failed to load the task's runners", err);
            if (this.taskId() === id) this.value = { copies: [], differs: [] };
        }
    }

    /** The All runners scope, when asked for: it needs two copies at least. */
    all(asked: boolean) {
        return asked && (this.value?.copies.length ?? 0) > 1;
    }

    /**
     * The runner picker's scope; none for a task on one runner that can't
     * be added to another (onAddRunner unset).
     */
    scope(asked: boolean, onAddRunner?: () => void): RunnerScope | undefined {
        const v = this.value;
        if (!v || v.copies.length === 0 || (v.copies.length === 1 && !onAddRunner))
            return undefined;
        return { copies: v.copies, all: this.all(asked), differs: v.differs, onAddRunner };
    }

    /** All runners' Run now: one run on each enabled copy the viewer may run. */
    startRuns(
        orgId: string,
        perms: string[],
        displayName: string,
        inputs?: Record<string, string>,
    ) {
        const rows = this.with(perms, "tasks.run.start")
            .filter((c) => c.enabled !== false)
            .map((c) => ({ ...c, displayName }));
        return startRuns(orgId, rows, inputs);
    }

    /** All runners' Delete: the Station copies go; a runwisp.toml copy stays. */
    async deleteAll(orgId: string, perms: string[]) {
        const ids = this.with(perms, "tasks.manage.delete")
            .filter((c) => c.source !== "toml")
            .map((c) => c.id);
        await Promise.all(ids.map((id) => deleteTask(orgId, id)));
    }

    /** Whether the viewer has p on some copy, or on every copy. */
    may(perms: string[], p: string, every = false) {
        const n = this.with(perms, p).length;
        return every ? n === this.value?.copies.length : n > 0;
    }

    /** The copies the viewer may act on with permission p. */
    with(perms: string[], p: string) {
        return (this.value?.copies ?? []).filter((c) => canTask(perms, p, c.id, c.runnerId));
    }
}
