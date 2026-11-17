import { type GranularPreset } from "@runwisp/station-ui";
import { taskRef } from "@runwisp/station-common";
import { apiClient } from "#lib/api/client.js";
import { unwrap } from "#lib/api/errors.js";

type Option = { label: string; value: string };

// The leaves that a grant on one task (or on every task of one runner) can
// hold. Creating a task isn't per task, so it isn't offered.
const TASK_ACTIONS: Option[] = [
    { label: "View", value: "read" },
    { label: "Start", value: "run.start" },
    { label: "Inputs", value: "run.inputs" },
    { label: "Stop", value: "run.stop" },
    { label: "Restart", value: "run.restart" },
    { label: "Delete runs", value: "run.delete" },
    { label: "Edit", value: "manage.edit" },
    { label: "Delete", value: "manage.delete" },
];

const RUNNER_ACTIONS: Option[] = [
    { label: "View", value: "read" },
    { label: "Edit", value: "manage.edit" },
    { label: "Delete", value: "manage.delete" },
    { label: "Tokens", value: "manage.tokens" },
    { label: "Restart", value: "manage.restart" },
    { label: "Upgrade", value: "manage.upgrade" },
];

// matcher returns the resource id of a "<prefix>.[id].<action>" grant whose
// action is one the preset offers. Anything else (a parent such as
// "tasks.[id].run", typed by hand) stays a custom permission, so the editor
// still shows it.
function matcher(prefix: string, actions: Option[], suffix = "") {
    return (p: string): string | null => {
        const m = /^([a-z]+)\.\[([^\]]+)\]\.(.+)$/.exec(p);
        if (!m || m[1] !== prefix || !m[3].startsWith(suffix)) return null;
        const action = m[3].slice(suffix.length);
        return actions.some((a) => a.value === action) ? m[2] : null;
    };
}

// buildGranularPresets wires the role editor's resource picker to the real
// task/runner list endpoints for the given org. Actions are catalog leaves the
// backend enforces per resource, so the "resource.[id].verb" strings the
// picker produces both validate and enforce.
export function buildGranularPresets(orgId: string): GranularPreset[] {
    // Both pickers search on the station, as the task one does.
    const fetchRunners = async (query: string): Promise<Option[]> => {
        const res = unwrap(
            await apiClient.GET("/api/v1/orgs/{orgId}/runners", {
                params: { path: { orgId }, query: { q: query.trim() || undefined, limit: 50 } },
            }),
        );
        return res.runners.map((r) => ({ label: r.id, value: r.id }));
    };

    return [
        {
            id: "task",
            name: "Specific task",
            resourceName: "Task",
            actions: TASK_ACTIONS,
            match: matcher("tasks", TASK_ACTIONS),
            format: (id, action) => `tasks.[${id}].${action}`,
            // Searched on the station: an org can hold far more tasks than a
            // picker should load.
            fetchResources: async (query: string) => {
                const res = unwrap(
                    await apiClient.GET("/api/v1/orgs/{orgId}/tasks", {
                        params: {
                            path: { orgId },
                            query: { sort: "name", q: query.trim() || undefined, limit: 50 },
                        },
                    }),
                );
                return res.tasks.map((t) => ({
                    label: taskRef(t.runnerId, t.displayName),
                    value: t.id,
                }));
            },
        },
        {
            id: "runner",
            name: "Specific runner",
            resourceName: "Runner",
            actions: RUNNER_ACTIONS,
            match: matcher("runners", RUNNER_ACTIONS),
            format: (id, action) => `runners.[${id}].${action}`,
            fetchResources: fetchRunners,
        },
        {
            id: "runner-tasks",
            name: "Tasks on runner",
            resourceName: "Runner",
            actions: TASK_ACTIONS,
            match: matcher("runners", TASK_ACTIONS, "tasks."),
            format: (id, action) => `runners.[${id}].tasks.${action}`,
            fetchResources: fetchRunners,
        },
    ];
}
