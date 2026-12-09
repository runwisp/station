<script lang="ts">
    import { goto, refreshAll } from "$app/navigation";
    import { page } from "$app/state";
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
    import { nameList } from "@runwisp/station-common";
    import type { PageData } from "./$types";

    let { data }: { data: PageData } = $props();
    let user = $derived(data.user);
    $effect(() => {
        pageTitle.detail = "New task";
    });

    // From the load; the picker's search replaces them.
    let runners = $derived<TaskRunner[]>(data.runners ?? []);
    let runnersLoaded = $derived(data.runners !== null);
    // A failed load must not fall through to the "No runners yet" state.
    let loadError = $derived(data.loadError);

    // Duplicate: the source's schedules start the form's.
    let schedules = $derived<TaskSchedule[]>(data.source?.schedules ?? []);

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
                        body: {
                            ...body,
                            runnerId,
                            enabled: true,
                            inputDefinition: task.inputDefinition,
                        },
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
        // Stay on the form with only the failed runners picked, to retry them.
        if (failed.length > 0) {
            const created = task.runnerIds.filter((_, i) => results[i].status === "fulfilled");
            toast.error(
                `Created ${task.name} on ${nameList(created)}, but not on ${failed
                    .map((f) => `${f.runnerId} (${errorMessage(f.err)})`)
                    .join(", ")}. Those runners are still picked to try again.`,
            );
            return failed.map((f) => f.runnerId);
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
        <TaskCreatePage
            {runners}
            from={data.source?.task}
            runnerId={page.url.searchParams.get("runner") ?? undefined}
            bind:schedules
            onSearchRunners={searchRunners}
            onCreate={handleCreate}
        />
    {:else if loadError}
        <div class="p-8">
            <ErrorState
                title="Couldn't open the form"
                message={loadError}
                onRetry={() => void refreshAll()}
            />
        </div>
    {/if}
</RequireOrg>
