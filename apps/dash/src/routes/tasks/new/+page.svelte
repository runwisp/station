<script lang="ts">
    import { goto, refreshAll } from "$app/navigation";
    import { page } from "$app/state";
    import { apiClient } from "#lib/api/client.js";
    import { toastError, unwrap } from "#lib/api/errors.js";
    import { pageTitle } from "#lib/page-title.svelte.js";
    import { ErrorState } from "@runwisp/ui";
    import {
        serializeSchedules,
        serializeSecretPatch,
        serializeTaskPayload,
    } from "#lib/api/mappers.js";
    import { listTaskRunners } from "#lib/api/runners.js";
    import { parseJsonRecord, parseJsonStringRecord } from "#lib/utils.js";
    import {
        TaskCreatePage,
        type Task,
        type TaskRunner,
        type TaskSchedule,
        type SecretPatch,
    } from "@runwisp/station-ui";
    import RequireOrg from "#lib/components/RequireOrg.svelte";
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
            copySecretsFrom?: string;
            secretPatch: SecretPatch;
        },
    ) {
        if (!user?.activeOrgId) return;
        const orgId = user.activeOrgId;

        const parsedScript = parseJsonRecord(task.script);
        const parsedInput = parseJsonStringRecord(task.defaultInput);
        const schedules = serializeSchedules(task.taskSchedules);
        const body = serializeTaskPayload(task, parsedScript, parsedInput, schedules);

        // One copy per runner, all or none: a runner that refuses fails the
        // whole create, and the error names it.
        let created;
        try {
            created = unwrap(
                await apiClient.POST("/api/v1/orgs/{orgId}/tasks", {
                    params: { path: { orgId } },
                    body: {
                        ...body,
                        runnerIds: task.runnerIds,
                        enabled: true,
                        inputDefinition: task.inputDefinition,
                        copySecretsFrom: task.copySecretsFrom,
                        secrets: serializeSecretPatch(task.secretPatch),
                    },
                }),
            );
        } catch (err) {
            // Rethrow so TaskCreatePage keeps the form instead of looking created.
            toastError(err, "Couldn't create the task.");
            throw err;
        }

        // Land on the new task: running it or checking its schedule is next.
        // A task on several runners (new ones, or added to) lands on all of them.
        const first = created.tasks[0].task.id;
        goto(
            data.taken.length > 0
                ? `/tasks/${data.source?.task.id ?? first}?runners=all`
                : created.tasks.length === 1
                  ? `/tasks/${first}`
                  : `/tasks/${first}?runners=all`,
        );
    }
</script>

<RequireOrg {user}>
    {#if runnersLoaded}
        <TaskCreatePage
            {runners}
            from={data.source?.task}
            takenRunners={data.taken}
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
