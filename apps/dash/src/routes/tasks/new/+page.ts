import { redirect } from "@sveltejs/kit";
import { errorMessage } from "#lib/api/errors.js";
import { getTaskRunner, listTaskRunners } from "#lib/api/runners.js";
import { can, forbiddenHref } from "#lib/auth/permissions.js";
import { fetchTaskDetail, type TaskDetail } from "#lib/task-detail.js";
import type { TaskRunner } from "@runwisp/station-ui";
import type { PageLoad } from "./$types";

// The runners to pick from arrive before the form renders, so "No runners
// yet" never flashes. ?from=<taskId> duplicates that task: the form starts
// as a copy of it; ?runner=<id> starts it on that runner.
export const load: PageLoad = async ({ parent, url }) => {
    const empty = {
        runners: null as TaskRunner[] | null,
        source: null as TaskDetail | null,
        loadError: null as string | null,
    };
    const { user } = await parent();
    const orgId = user?.activeOrgId;
    if (!orgId) return empty;
    if (!can(user.permissions, "tasks.manage.create"))
        redirect(307, forbiddenHref("tasks.manage.create"));
    const from = url.searchParams.get("from");
    const runner = url.searchParams.get("runner");
    try {
        const [runners, source] = await Promise.all([
            listTaskRunners(orgId),
            from ? fetchTaskDetail(orgId, from, false) : null,
        ]);
        // Past the first page of runners: fetch it, so the picker shows it picked.
        if (runner && !runners.some((r) => r.id === runner)) {
            const r = await getTaskRunner(orgId, runner).catch(() => null);
            if (r) runners.unshift(r);
        }
        return { ...empty, runners, source };
    } catch (err) {
        return { ...empty, loadError: errorMessage(err, "Failed to load the form.") };
    }
};
