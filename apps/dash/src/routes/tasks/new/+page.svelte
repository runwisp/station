<script lang="ts">
    import { goto } from "$app/navigation";
    import { apiClient } from "#lib/api/client.js";
    import { errorMessage, toastError, unwrap } from "#lib/api/errors.js";
    import { pageTitle } from "#lib/page-title.svelte.js";
    import { ErrorState } from "@runwisp/ui";
    import { toast } from "@runwisp/ui/utils/toast.svelte.js";
    import { serializeSchedules, serializeTaskPayload } from "#lib/api/mappers.js";
    import { listTaskRunners } from "#lib/api/runners.js";
    import { parseJsonRecord, parseJsonStringRecord } from "#lib/utils.js";
    import {
        TaskCreatePage,
        type Task,
        type TaskRunner,
        type TaskSchedule,
    } from "@runwisp/station-ui";
    import RequireOrg from "#lib/components/RequireOrg.svelte";
    import type { PageData } from "./$types";

    let { data }: { data: PageData } = $props();
    let user = $derived(data.user);
    $effect(() => {
        pageTitle.detail = "New task";
    });

    // From the load; the picker's search and Retry replace them.
    let runners = $derived<TaskRunner[]>(data.runners ?? []);
    let runnersLoaded = $derived(data.runners !== null);
    // A failed load must not fall through to the "No runners yet" state.
    let loadError = $derived(data.loadError);

    async function loadRunners() {
        if (!user?.activeOrgId) return;
        const orgId = user.activeOrgId;
        loadError = null;
        runnersLoaded = false;
        try {
            runners = await listTaskRunners(orgId);
            runnersLoaded = true;
        } catch (err) {
            loadError = errorMessage(err, "Failed to load runners.");
        }
    }

    // The picker's search: only the newest answer lands.
    let searchSeq = 0;
    async function searchRunners(q: string) {
        if (!user?.activeOrgId) return;
        const seq = ++searchSeq;
        try {
            const found = await listTaskRunners(user.activeOrgId, q);
            if (seq === searchSeq) runners = found;
        } catch (err) {
            toastError(err, "Couldn't search the runners.");
        }
    }

    async function handleCreate(
        task: Omit<
            Task,
            | "id"
            | "runnerId"
            | "enabled"
            | "lastRunAt"
            | "lastRunStatus"
            | "nextRunAt"
            | "scheduleSummary"
        > & {
            runnerIds: string[];
            taskSchedules: TaskSchedule[];
        },
    ) {
        if (!user?.activeOrgId) return;
        const orgId = user.activeOrgId;

        const parsedScript = parseJsonRecord(task.script);
        const parsedInput = parseJsonStringRecord(task.defaultInput);
        const schedules = serializeSchedules(task.taskSchedules);
        const body = serializeTaskPayload(task, parsedScript, parsedInput, schedules);

        // One task per runner: names are unique per runner, not per org.
        const results = await Promise.allSettled(
            task.runnerIds.map(async (runnerId) =>
                unwrap(
                    await apiClient.POST("/api/v1/orgs/{orgId}/tasks", {
                        params: { path: { orgId } },
                        body: { ...body, runnerId, enabled: true },
                    }),
                ),
            ),
        );
        const failed = task.runnerIds.flatMap((runnerId, i) => {
            const r = results[i];
            return r.status === "rejected" ? [{ runnerId, err: r.reason as unknown }] : [];
        });

        // Rethrow so TaskCreatePage keeps the form instead of looking created.
        if (failed.length === results.length) {
            toastError(failed[0].err, "Couldn't create the task.");
            throw failed[0].err;
        }
        if (failed.length > 0) {
            toast.error(
                `Couldn't create the task on ${failed
                    .map((f) => `${f.runnerId} (${errorMessage(f.err)})`)
                    .join(", ")}.`,
            );
        }

        // Land on the new task: running it or checking its schedule is next.
        // Several copies land on the list, filtered to them.
        const first = results[0];
        goto(
            results.length === 1 && first.status === "fulfilled"
                ? `/tasks/${first.value.task.task.id}`
                : `/tasks?q=${encodeURIComponent(task.name)}`,
        );
    }
</script>

<RequireOrg {user}>
    {#if runnersLoaded}
        <TaskCreatePage {runners} onSearchRunners={searchRunners} onCreate={handleCreate} />
    {:else if loadError}
        <div class="p-8">
            <ErrorState title="Couldn't load runners" message={loadError} onRetry={loadRunners} />
        </div>
    {/if}
</RequireOrg>
