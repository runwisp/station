import { untrack } from "svelte";
import { canTask } from "#lib/auth/permissions.js";
import { fetchTaskCopies, type TaskCopies } from "#lib/task-detail.js";
import { RunnerDrafts, type RunnerScope } from "@runwisp/station-ui";
import { startRuns } from "#lib/start-runs.js";
import { deleteTask, saveOnRunners } from "#lib/task-edit.js";

/** Whether ?runners= picks several runners, so the runs list waits for the copies. */
export const manyAsked = (param: string | null) => param === "all" || !!param?.includes(",");

/**
 * The task page's copies of its task on every runner, with each runner's
 * unsaved edits. Moving to another copy of the same task keeps both; another
 * task loads afresh. Construct it during component init.
 */
export class TaskCopiesState {
    value = $state<TaskCopies | null>(null);
    readonly drafts = new RunnerDrafts();

    constructor(
        private readonly orgId: () => string | null | undefined,
        private readonly taskId: () => string | undefined,
    ) {
        $effect(() => {
            const id = taskId();
            untrack(() => {
                if (!this.mine(id)) {
                    this.value = null;
                    this.drafts.reset();
                }
                void this.load();
            });
        });
    }

    /** Whether id is a copy of the task loaded. */
    private mine(id: string | undefined) {
        return !!this.value?.copies.some((c) => c.id === id);
    }

    async load() {
        const orgId = this.orgId();
        const id = this.taskId();
        if (!orgId || !id) return;
        try {
            const res = await fetchTaskCopies(orgId, id);
            const now = this.taskId();
            if (now !== id && !res.copies.some((c) => c.id === now)) return;
            this.value = res;
            for (const [runnerId, d] of Object.entries(res.details))
                this.drafts.load(runnerId, d.task, d.schedules);
        } catch (err) {
            // No picker; the page shows this runner's copy.
            console.error("Failed to load the task's runners", err);
            if (this.taskId() === id) this.value = { copies: [], details: {} };
        }
    }

    /**
     * The runners ?runners= picks, all of them when it's absent (or "all"),
     * the one on screen first.
     */
    picked(param: string | null, shown: string | undefined): string[] {
        const all = this.value?.copies.map((c) => c.runnerId) ?? (shown ? [shown] : []);
        const asked =
            param && param !== "all" ? all.filter((id) => param.split(",").includes(id)) : [];
        const list = asked.length > 0 ? asked : all;
        return shown && list.includes(shown) ? [shown, ...list.filter((id) => id !== shown)] : list;
    }

    /** The page URL picking runnerIds: the copy on screen stays, unless dropped. */
    pickUrl(from: URL, runnerIds: string[], shownId: string): URL | null {
        const copies = this.value?.copies ?? [];
        const list = copies.filter((c) => runnerIds.includes(c.runnerId));
        if (list.length === 0) return null;
        // eslint-disable-next-line svelte/prefer-svelte-reactivity -- a fresh URL for goto, never rendered
        const url = new URL(from);
        url.pathname = `/tasks/${(list.find((c) => c.id === shownId) ?? list[0]).id}`;
        if (list.length === copies.length) url.searchParams.delete("runners");
        else url.searchParams.set("runners", list.map((c) => c.runnerId).join(","));
        return url;
    }

    /**
     * The runner picker's scope; none for a task on one runner that can't
     * be added to another (onAddRunner unset).
     */
    scope(
        selected: string[],
        select: (runnerIds: string[]) => void,
        onAddRunner?: () => void,
    ): RunnerScope | undefined {
        const v = this.value;
        if (!v || v.copies.length === 0 || (v.copies.length === 1 && !onAddRunner))
            return undefined;
        return { copies: v.copies, selected, select, drafts: this.drafts, onAddRunner };
    }

    /** Saves the runners' drafts, then reloads the copies (which drops saved drafts). */
    async save(orgId: string, taskId: string, runnerIds: string[]) {
        const details = this.value?.details ?? {};
        const edits = runnerIds.flatMap((runnerId) => {
            const d = details[runnerId];
            if (!d) return [];
            const { schedules, ...form } = this.drafts.form(runnerId);
            // A service has no schedules: the ones left from its task days go.
            const taskSchedules = form.kind === "service" ? [] : schedules;
            return [
                {
                    runnerId,
                    saved: { ...d.task, taskSchedules: d.schedules },
                    edited: { ...d.task, ...form, taskSchedules },
                },
            ];
        });
        try {
            await saveOnRunners(orgId, taskId, edits);
        } finally {
            await this.load();
        }
    }

    /** Run now on the runners: one run on each enabled copy the viewer may run. */
    startRuns(
        orgId: string,
        perms: string[],
        runnerIds: string[],
        displayName: string,
        inputs?: Record<string, string>,
    ) {
        const rows = this.with(perms, "tasks.run.start", runnerIds)
            .filter((c) => c.enabled !== false)
            .map((c) => ({ ...c, displayName }));
        return startRuns(orgId, rows, inputs);
    }

    /** Delete on the runners: the Station copies go; a runwisp.toml copy stays. */
    async delete(orgId: string, perms: string[], runnerIds: string[]) {
        const ids = this.with(perms, "tasks.manage.delete", runnerIds)
            .filter((c) => c.source !== "toml")
            .map((c) => c.id);
        await Promise.all(ids.map((id) => deleteTask(orgId, id)));
    }

    /** Whether the viewer has p on some of the runners' copies, or on every one. */
    may(perms: string[], p: string, runnerIds: string[], every = false) {
        const n = this.with(perms, p, runnerIds).length;
        return every ? n === runnerIds.length : n > 0;
    }

    /** The runners' copies the viewer may act on with permission p. */
    with(perms: string[], p: string, runnerIds: string[]) {
        return (this.value?.copies ?? []).filter(
            (c) => runnerIds.includes(c.runnerId) && canTask(perms, p, c.id, c.runnerId),
        );
    }

    /** Whether the runners' copies fire different triggers (which save to all at once). */
    triggersDiffer(runnerIds: string[]) {
        const of = (id: string) =>
            JSON.stringify(
                this.value?.details[id]?.triggers.map((t) => [
                    t.targetName ?? t.targetTaskId,
                    t.condition,
                ]),
            );
        const all = runnerIds.map(of);
        return all.some((t) => t !== all[0]);
    }
}
