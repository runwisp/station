<script lang="ts">
    import { untrack } from "svelte";
    import { goto } from "$app/navigation";
    import { CirclePause, CirclePlay, KeyRound, Plus, Trash, X } from "@lucide/svelte";
    import {
        AlertDialog,
        Button,
        DataGrid,
        Dropdown,
        EmptyState,
        ErrorState,
        FilterBar,
        LinkButton,
        PageContainer,
        TickingNow,
        type FilterValues,
    } from "@runwisp/ui";
    import { formatRelativeTime } from "@runwisp/ui/utils/format.js";
    import { CrudToolbar, CursorPager, PageTitle, pagerVisible } from "@runwisp/station-ui";
    import { plural } from "@runwisp/station-common";
    import { apiClient } from "#lib/api/client.js";
    import { toastError, unwrapVoid } from "#lib/api/errors.js";
    import { can } from "#lib/auth/permissions.js";
    import { liveRefresh } from "#lib/live-refresh.js";
    import { PagedList } from "#lib/paged-list.svelte.js";
    import { writeTableQuery } from "#lib/table-state.js";
    import RequireOrg from "#lib/components/RequireOrg.svelte";
    import { deleteCheckIn, fetchCheckIns, patchCheckIn } from "#lib/checkins/api.js";
    import {
        checkInHref,
        someNames,
        troubleNames,
        statusLabel,
        type CheckIn,
        type CheckInList,
    } from "#lib/checkins/checkins.js";
    import { scheduleText } from "#lib/checkins/schedule.js";
    import ListBanners from "#lib/checkins/ListBanners.svelte";
    import PingKeyDialog from "#lib/checkins/PingKeyDialog.svelte";
    import StateLabel from "#lib/checkins/StateLabel.svelte";
    import type { PageData } from "./$types";

    let { data }: { data: PageData } = $props();
    let user = $derived(data.user);
    let orgId = $derived(user?.activeOrgId ?? "");
    let perms = $derived(user?.permissions ?? []);
    let canEdit = $derived(can(perms, "checkins.manage.edit"));
    let canDelete = $derived(can(perms, "checkins.manage.delete"));
    let canRotate = $derived(can(perms, "checkins.manage.key"));

    let filter = $state<FilterValues>(untrack(() => ({ ...data.filter })));
    const q = $derived(String(filter.q ?? "").trim());
    const machine = $derived(String(filter.machine ?? ""));
    const oldKey = $derived(!!filter.oldKey);

    const list: PagedList<CheckInList> = new PagedList(
        (after) =>
            orgId
                ? fetchCheckIns(orgId, {
                      q: q || undefined,
                      machine: machine || undefined,
                      oldKey: oldKey || undefined,
                      limit: list.pages.pageSize,
                      after,
                  })
                : undefined,
        () => [q, machine, oldKey, list.pages.pageSize],
        (p) => p.checkIns,
        "Failed to load check-ins.",
    );
    const pages = list.pages;
    const rows = $derived(list.page?.checkIns ?? []);

    $effect.pre(() => {
        const { list: page, loadError, cursors, filter: seeded } = data;
        untrack(() => {
            filter = { ...seeded };
            list.adopt(page, loadError, cursors);
        });
    });
    function setFilter(to: FilterValues) {
        filter = { ...filter, ...to };
        pages.reset();
    }
    // Typing in the search box changes q alone.
    let lastQ = untrack(() => q);
    $effect(() => {
        if (q === lastQ) return;
        lastQ = q;
        untrack(() => pages.reset());
    });
    $effect(() =>
        writeTableQuery(
            { values: { q, machine, oldKey: oldKey ? "1" : "" }, page: 1, pageSize: 0 },
            { pageSize: 0 },
            { after: pages.trail },
        ),
    );
    $effect(() => list.refetch(!!orgId));
    $effect(() => {
        if (!orgId) return;
        return liveRefresh(() => list.load(true));
    });

    const clock = new TickingNow(1000);
    $effect(() => clock.start());

    const filtering = $derived(!!(q || machine || oldKey));
    const none = $derived(list.loaded && rows.length === 0 && pages.index === 0 && !filtering);
    // With one machine the column would repeat itself.
    const withMachines = $derived(!machine && (list.page?.machineCount ?? 0) > 1);

    let listWidth = $state(0);
    const wide = $derived(listWidth === 0 || listWidth >= 920);
    const phone = $derived(listWidth > 0 && listWidth < 530);
    const rowLinks: Record<string, HTMLAnchorElement | undefined> = $state({});

    let keyOpen = $state(false);
    let toDelete = $state("");
    let deleteOpen = $state(false);

    async function act(what: () => Promise<unknown>, failure: string) {
        try {
            await what();
        } catch (err) {
            toastError(err, failure);
        }
        await list.load();
    }
    const setDisabled = (name: string, disabled: boolean) =>
        act(
            () => patchCheckIn(orgId, name, { disabled }),
            `Couldn't ${disabled ? "disable" : "enable"} ${name}.`,
        );
    const removeMachine = (m: string) =>
        act(async () => {
            unwrapVoid(
                await apiClient.DELETE("/api/v1/orgs/{orgId}/check-in-machines/{machine}", {
                    params: { path: { orgId, machine: m } },
                }),
            );
            if (machine === m) setFilter({ machine: "" });
        }, `Couldn't remove ${m}.`);

    // The machines a row is about: those in trouble by name, else how many.
</script>

{#snippet nameCell(row: CheckIn)}
    <a bind:this={rowLinks[row.name]} href={checkInHref(row.name, machine)} class="block min-w-0">
        <div class="truncate font-medium text-on-surface">{row.name}</div>
        {#if phone}
            <div class="mt-0.5">{@render stateCell(row)}</div>
        {/if}
    </a>
{/snippet}

{#snippet stateCell(row: CheckIn)}
    <StateLabel state={row.state} label={statusLabel(row)} />
{/snippet}

{#snippet machinesCell(row: CheckIn)}
    <div class="truncate text-sm text-on-surface-muted">
        {#if row.machines === 1 && !row.down}
            {#if row.machine}<span class="font-mono text-on-surface">{row.machine}</span>{:else}Not
                named{/if}
        {:else if row.machines > 0}
            {#if row.trouble.length > 0 && !row.disabled}
                <span class="font-mono text-on-surface">{troubleNames(row)}</span>
                of {row.machines}
            {:else}
                {plural(row.machines, "machine")}
            {/if}
            {#if row.down > 0 && !row.disabled}
                · <span class="font-mono">{someNames(row.downNames, row.down)}</span> down
            {/if}
        {/if}
    </div>
{/snippet}

{#snippet scheduleCell(row: CheckIn)}
    <span
        class="line-clamp-2 text-sm text-on-surface-muted"
        title={row.cron
            ? `${scheduleText(row.cron)} · ${row.cron} · ${row.timezone || "UTC"}`
            : undefined}>{row.cron ? scheduleText(row.cron) : ""}</span
    >
{/snippet}

{#snippet lastPingCell(row: CheckIn)}
    <span class="text-sm whitespace-nowrap text-on-surface-muted"
        >{row.lastPingAt ? formatRelativeTime(row.lastPingAt, clock.now) : ""}</span
    >
{/snippet}

{#snippet chip(label: string, clear: () => void)}
    <button
        type="button"
        class="inline-flex items-center gap-1.5 rounded-[3px] px-3 py-2 font-mono text-sm text-primary bevel-primary"
        aria-label="Clear filter {label}"
        onclick={clear}
    >
        {label}
        <X size={14} />
    </button>
{/snippet}

{#snippet pager()}
    <CursorPager {pages} count={rows.length} bind:pageSize={pages.pageSize} />
{/snippet}

{#snippet newButton()}
    <LinkButton size="sm" variant="primary" href="/check-ins/new">
        {#snippet icon()}<Plus size={16} />{/snippet}
        New check-in
    </LinkButton>
{/snippet}

<RequireOrg {user}>
    <PageContainer>
        <PageTitle title="Check-ins" />

        {#if list.error}
            <ErrorState
                title="Couldn't load check-ins"
                message={list.error}
                onRetry={() => list.load()}
            />
        {:else}
            <div class="flex flex-col space-y-3" bind:clientWidth={listWidth}>
                {#if list.page}
                    <ListBanners
                        list={list.page}
                        {machine}
                        oldKeyOnly={oldKey}
                        {canEdit}
                        now={clock.now}
                        onMachine={(m) => setFilter({ machine: m, q: "" })}
                        onOldKey={() => setFilter({ oldKey: "1" })}
                        onRemove={removeMachine}
                    />
                {/if}

                <CrudToolbar>
                    {#snippet actions()}
                        {#if canEdit}
                            {#if !none}{@render newButton()}{/if}
                            <Dropdown
                                triggerLabel="More actions"
                                items={[
                                    {
                                        label: "Ping key",
                                        icon: KeyRound,
                                        onClick: () => (keyOpen = true),
                                    },
                                ]}
                            />
                        {/if}
                    {/snippet}
                    {#snippet filters()}
                        {#if !none}
                            <FilterBar
                                fields={[
                                    {
                                        type: "search",
                                        key: "q",
                                        fields: [],
                                        placeholder: "Search…",
                                    },
                                ]}
                                bind:values={filter}
                            />
                            {#each q && !machine ? (list.page?.machineMatches ?? []) : [] as m (m)}
                                <Button
                                    size="sm"
                                    variant="secondary"
                                    onclick={() => setFilter({ machine: m, q: "" })}
                                    ><span class="font-mono">{m}</span></Button
                                >
                            {/each}
                            {#if machine}
                                {@render chip(machine, () => setFilter({ machine: "" }))}
                            {/if}
                            {#if oldKey}
                                {@render chip("Old key", () => setFilter({ oldKey: "" }))}
                            {/if}
                        {/if}
                    {/snippet}
                </CrudToolbar>

                <DataGrid
                    columns={[
                        { key: "name", label: "Check-in", render: nameCell },
                        ...(phone ? [] : [{ key: "state", label: "Status", render: stateCell }]),
                        ...(wide && withMachines
                            ? [{ key: "machines", label: "Machines", render: machinesCell }]
                            : []),
                        ...(wide ? [{ key: "cron", label: "Schedule", render: scheduleCell }] : []),
                        ...(phone
                            ? []
                            : [
                                  {
                                      key: "lastPingAt",
                                      label: "Last ping",
                                      width: "140px",
                                      render: lastPingCell,
                                  },
                              ]),
                    ]}
                    data={rows}
                    rowKey="name"
                    onRowClick={(row) => rowLinks[row.name]?.click()}
                    stickyHeader
                    showHeader={!phone}
                    loading={list.loading}
                    emptyState={none ? empty : undefined}
                    emptyMessage="No check-ins match."
                    footer={pagerVisible(pages, rows.length) ? pager : undefined}
                    rowAction={canEdit || canDelete ? rowActions : undefined}
                />
            </div>
        {/if}
    </PageContainer>

    {#if canEdit}
        <PingKeyDialog
            bind:open={keyOpen}
            {orgId}
            {canRotate}
            onRotated={() => void list.load(true)}
        />
    {/if}
</RequireOrg>

{#snippet rowActions(row: CheckIn)}
    <Dropdown
        triggerLabel="Actions for {row.name}"
        items={[
            ...(canEdit
                ? [
                      {
                          label: row.disabled ? "Enable" : "Disable",
                          icon: row.disabled ? CirclePlay : CirclePause,
                          onClick: () => setDisabled(row.name, !row.disabled),
                      },
                  ]
                : []),
            ...(canEdit && canDelete ? [{ divider: true }] : []),
            ...(canDelete
                ? [
                      {
                          label: "Delete check-in",
                          icon: Trash,
                          danger: true,
                          onClick: () => {
                              toDelete = row.name;
                              deleteOpen = true;
                          },
                      },
                  ]
                : []),
        ]}
    />
{/snippet}

{#snippet empty()}
    <EmptyState title="No check-ins yet">
        {#snippet actions()}
            {#if canEdit}
                <Button variant="primary" onclick={() => goto("/check-ins/new")}>
                    {#snippet icon()}<Plus size={16} />{/snippet}
                    New check-in
                </Button>
            {/if}
        {/snippet}
    </EmptyState>
{/snippet}

<AlertDialog
    bind:open={deleteOpen}
    title="Delete {toDelete}?"
    description="Its ping history is deleted too. If a machine still pings it, it comes back empty."
    confirmLabel="Delete check-in"
    onConfirm={() => act(() => deleteCheckIn(orgId, toDelete), `Couldn't delete ${toDelete}.`)}
/>
