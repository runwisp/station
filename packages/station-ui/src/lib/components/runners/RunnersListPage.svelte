<script lang="ts">
    import PageTitle from "../PageTitle.svelte";
    import { savedPageSize } from "../../utils/page-size.js";
    import { untrack } from "svelte";
    import {
        Dropdown,
        Button,
        StatusDot,
        TickingNow,
        PageContainer,
        DataGrid,
        isBlank,
        type FilterField,
        type FilterValues,
        type TableQuery,
        seedValues,
        FilterBar,
        AlertDialog,
        EmptyState,
        Badge,
    } from "@runwisp/ui";
    import CrudToolbar from "../crud/CrudToolbar.svelte";
    import CursorPager, { pagerVisible } from "../crud/CursorPager.svelte";
    import type { CursorPages } from "../../utils/cursor-pages.svelte.js";
    import RotateTokensDialog from "./RotateTokensDialog.svelte";
    import { Plus, SquarePen, Trash, Server, Pause, Play, KeyRound } from "@lucide/svelte";
    import { formatBytes, formatRelativeTime } from "@runwisp/ui/utils/format.js";

    import type { Runner } from "./types.js";
    import {
        FRESH_MS,
        runnerStatus,
        RUNNER_TONE_TEXT,
        tokenExpiryDays,
        tokenExpiryLabel,
    } from "./presence.js";
    import { isOlderVersion, newestVersion as newestOf } from "./daemon-version.js";

    let {
        runners = [] as Runner[],
        pages,
        onCreate,
        canEdit = false,
        onEdit,
        onDelete,
        onToggle,
        onSetEnabled,
        onRotateTokens,
        initialQuery,
        onQueryChange,
        loading = false,
    } = $props<{
        runners: Runner[];
        /** Where the host stands in the paged list; it loads the page on screen. */
        pages: CursorPages;
        /** True until the first fetch lands, so the empty state doesn't flash. */
        loading?: boolean;
        /**
         * Write actions (onCreate, onDelete, ...): omit for read-only members to
         * hide controls. onDelete and onToggle report their own success and
         * failure toasts; the page only shows progress.
         */
        onCreate?: () => void;
        /** Labels the row's open action "Edit configuration" over "View runner". */
        canEdit?: boolean;
        onEdit: (runner: Runner) => void;
        onDelete?: (ids: string[]) => Promise<void>;
        onToggle?: (runner: Runner) => Promise<void>;
        /** Bulk enable/disable of the selected runners. */
        onSetEnabled?: (ids: string[], enabled: boolean) => Promise<void>;
        /**
         * Mint a new token per runner (revokeOld: revoke its other tokens
         * after) and return the ones minted, shown once in a dialog.
         */
        onRotateTokens?: (
            ids: string[],
            revokeOld: boolean,
        ) => Promise<{ runnerId: string; token: string }[]>;
        initialQuery?: TableQuery;
        onQueryChange?: (query: TableQuery) => void;
    }>();

    // Both run on the station, over every runner of the org.
    const filterFields: FilterField[] = [
        { type: "search", key: "q", fields: ["id"], placeholder: "Filter runners…" },
        {
            type: "select",
            key: "status",
            label: "Status",
            primary: true,
            options: [
                { value: "", label: "Any status" },
                { value: "online", label: "Online" },
                { value: "offline", label: "Offline" },
                { value: "disabled", label: "Disabled" },
            ],
        },
    ];

    // Seed once from the host's initial (URL-derived) query; untracked read
    // (it never mutates after mount) avoids state_referenced_locally.
    const iq = untrack(() => initialQuery);

    let selectedRows = $state<Runner[]>([]);
    let filterValues = $state<FilterValues>(seedValues(filterFields, iq?.values));
    let currentPageSize = $state(iq?.pageSize ?? savedPageSize());
    let isListLoading = $state(false);
    let listConfirmOpen = $state(false);
    let listToDeleteIds = $state<string[]>([]);

    const filtering = $derived(Object.values(filterValues).some((v) => !isBlank(v)));
    // A selection belongs to the page it was made on.
    $effect(() => {
        void pages.after;
        selectedRows = [];
    });

    const query = $derived<TableQuery>({
        values: { ...filterValues },
        page: 1,
        pageSize: currentPageSize,
    });
    $effect(() => onQueryChange?.(query));

    function listPromptDelete(ids: string[]) {
        listToDeleteIds = ids;
        listConfirmOpen = true;
    }

    async function handleConfirmDelete() {
        listConfirmOpen = false;
        isListLoading = true;
        try {
            await onDelete?.(listToDeleteIds);
            selectedRows = [];
        } finally {
            isListLoading = false;
        }
    }

    async function handleSetEnabled(enabled: boolean) {
        isListLoading = true;
        try {
            await onSetEnabled?.(
                selectedRows.map((r: Runner) => r.id),
                enabled,
            );
            selectedRows = [];
        } finally {
            isListLoading = false;
        }
    }

    let rotateDialog = $state<RotateTokensDialog>();
    async function rotateTokens(ids: string[], revokeOld: boolean) {
        isListLoading = true;
        try {
            const rotated = (await onRotateTokens?.(ids, revokeOld)) ?? [];
            selectedRows = [];
            return rotated;
        } finally {
            isListLoading = false;
        }
    }

    async function handleToggle(runner: Runner) {
        isListLoading = true;
        try {
            await onToggle?.(runner);
        } finally {
            isListLoading = false;
        }
    }

    // Ticks the Last seen column without a refetch.
    const clock = new TickingNow(1000);
    $effect(() => clock.start());

    // "v1.7.0 · update available" when a runner trails the newest daemon
    // connected to this station. Deliberately local: no release lookup.
    const newestVersion = $derived(newestOf(runners.map((r: Runner) => r.version)));
    // ponytail: sorts only the loaded page. The backend pages by runner id and
    // online state lives in memory, so a server-side online-first order needs
    // a status-aware cursor; runner lists rarely span pages.
    // Each row's name link; clicking it lets the app's router take the row click.
    const rowLinks: Record<string, HTMLAnchorElement | undefined> = $state({});

    // The list's own width (beside the sidebar a laptop window is narrow);
    // 0 until measured, read as wide.
    let listWidth = $state(0);
    const wide = $derived(listWidth === 0 || listWidth >= 760);
    // A phone keeps just the name, with the state under it.
    const phone = $derived(listWidth > 0 && listWidth < 440);

    const onlineFirst = $derived(
        [...runners].sort(
            (a: Runner, b: Runner) => Number(b.status === "active") - Number(a.status === "active"),
        ),
    );
</script>

{#snippet runnerNameCell(row: Runner)}
    <!-- A real link, so middle-click and "open in new tab" work; a click
         anywhere else on the row follows it too (onRowClick). -->
    <a
        bind:this={rowLinks[row.id]}
        href="/runners/{row.id}"
        class="block min-w-0 cursor-pointer text-left"
    >
        <div>
            <div class="text-on-surface flex items-center gap-2 truncate font-medium">
                {row.id}
                {#if row.stationDispatch === false}
                    <Badge
                        variant="default"
                        size="sm"
                        tooltip="Station dispatch is off: it only runs tasks from its runwisp.toml"
                        >runwisp.toml only</Badge
                    >
                {/if}
                {#if tokenExpiryDays(row.tokenExpiresAt, clock.now.getTime()) !== null}
                    <Badge
                        variant="warning"
                        size="sm"
                        tooltip="Rotate it: create a new token, put it in the daemon's config, then revoke the old one"
                        >{tokenExpiryLabel(
                            tokenExpiryDays(row.tokenExpiresAt, clock.now.getTime()) ?? 0,
                        )}</Badge
                    >
                {/if}
            </div>
            <!-- A phone has no Status column: the state goes under the name. -->
            {#if phone}
                <div class="mt-0.5">{@render runnerStatusCell(row)}</div>
            {/if}
            <!-- With no daemon connected the Status column already says so. -->
            <div class={["text-on-surface-muted text-xs", phone && "hidden"]}>
                {#if row.activeConnections > 0}
                    {row.activeConnections}
                    {row.activeConnections === 1 ? "daemon" : "daemons"}{#if row.version}{" "}· v{row.version.replace(
                            /^v/,
                            "",
                        )}{#if newestVersion && isOlderVersion(row.version, newestVersion)}
                            <span class="text-warning"> · update available</span>{/if}{/if}
                {/if}
            </div>
        </div>
    </a>
{/snippet}

{#snippet runnerStatusCell(row: Runner)}
    {@const st = runnerStatus(row.status !== "disabled", row.status === "active", row.lastSeenAt)}
    <span class="flex items-center gap-2 text-sm whitespace-nowrap {RUNNER_TONE_TEXT[st.tone]}">
        <StatusDot tone={st.tone} />
        {st.label}
    </span>
{/snippet}

{#snippet runnerHostCell(row: Runner)}
    {#if row.system}
        <div class="max-w-48 text-sm">
            <div class="text-on-surface truncate font-mono" title={row.system.host}>
                {row.system.host || "—"}
            </div>
            <div class="text-on-surface-muted text-xs">{row.system.os} / {row.system.arch}</div>
        </div>
    {:else}
        <span class="text-on-surface-faint text-sm">—</span>
    {/if}
{/snippet}

{#snippet runnerLoadCell(row: Runner)}
    {#if row.system}
        <div class="text-sm whitespace-nowrap tabular-nums">
            <div class="text-on-surface">{row.system.cpuUsage.toFixed(0)}% CPU</div>
            <div class="text-on-surface-muted text-xs">
                {formatBytes(row.system.memUsed)} / {formatBytes(row.system.memTotal)}
            </div>
        </div>
    {:else}
        <span class="text-on-surface-faint text-sm">—</span>
    {/if}
{/snippet}

{#snippet runnerLastSeenCell(row: Runner)}
    <!-- The live heartbeat while connected (a stale one reads as its age),
         else when the newest connection closed. -->
    {@const seen = row.lastHeartbeat ?? row.lastSeenAt}
    <div class="text-on-surface-muted text-sm whitespace-nowrap">
        {#if row.lastHeartbeat && clock.now.getTime() - new Date(row.lastHeartbeat).getTime() <= FRESH_MS}
            Now
        {:else if seen}
            {formatRelativeTime(new Date(seen), clock.now)}
        {:else}
            <span class="text-on-surface-faint">—</span>
        {/if}
    </div>
{/snippet}

{#snippet runnerAction(row: Runner)}
    <Dropdown
        triggerLabel="Actions for {row.id}"
        items={[
            {
                label: canEdit ? "Edit configuration" : "View runner",
                icon: SquarePen,
                onClick: () => onEdit(row),
            },
            ...(onToggle
                ? [
                      {
                          label: row.enabled ? "Disable runner" : "Enable runner",
                          icon: row.enabled ? Pause : Play,
                          onClick: () => handleToggle(row),
                      },
                  ]
                : []),
            ...(onDelete
                ? [
                      { divider: true },
                      {
                          label: "Delete",
                          icon: Trash,
                          danger: true,
                          onClick: () => listPromptDelete([row.id]),
                      },
                  ]
                : []),
        ]}
    />
{/snippet}

<PageContainer>
    <PageTitle title="Runners">
        {#snippet actions()}
            {#if onCreate}
                <Button size="sm" variant="primary" onclick={onCreate}>
                    {#snippet icon()}<Plus size={16} />{/snippet}
                    Connect runner
                </Button>
            {/if}
        {/snippet}
    </PageTitle>

    <div class="flex flex-col space-y-4" bind:clientWidth={listWidth}>
        <CrudToolbar
            selectedCount={selectedRows.length}
            onClearSelection={() => (selectedRows = [])}
        >
            {#snippet filters()}
                <FilterBar fields={filterFields} bind:values={filterValues} />
            {/snippet}
            {#snippet bulkActions(count)}
                {#if onSetEnabled}
                    <Button variant="secondary" size="sm" onclick={() => handleSetEnabled(false)}>
                        {#snippet icon()}<Pause size={14} />{/snippet} Disable {count}
                    </Button>
                    <Button variant="secondary" size="sm" onclick={() => handleSetEnabled(true)}>
                        {#snippet icon()}<Play size={14} />{/snippet} Enable {count}
                    </Button>
                {/if}
                {#if onRotateTokens}
                    <Button
                        variant="secondary"
                        size="sm"
                        onclick={() => rotateDialog?.prompt(selectedRows.map((r: Runner) => r.id))}
                    >
                        {#snippet icon()}<KeyRound size={14} />{/snippet} Rotate tokens
                    </Button>
                {/if}
                {#if onDelete}
                    <Button
                        variant="secondary"
                        size="sm"
                        onclick={() => listPromptDelete(selectedRows.map((m) => m.id))}
                    >
                        {#snippet icon()}<Trash size={14} />{/snippet} Delete {count}
                    </Button>
                {/if}
            {/snippet}
        </CrudToolbar>

        {#snippet pager()}
            <CursorPager {pages} count={runners.length} bind:pageSize={currentPageSize} />
        {/snippet}
        <DataGrid
            footer={pagerVisible(pages, runners.length) ? pager : undefined}
            columns={[
                {
                    key: "id",
                    label: "Runner",
                    render: runnerNameCell,
                },
                ...(phone ? [] : [{ key: "status", label: "Status", render: runnerStatusCell }]),
                // A narrow list keeps name, state and last seen, and no bulk
                // selection; the runner's page has the machine details.
                ...(wide
                    ? [
                          { key: "system.host", label: "Host", render: runnerHostCell },
                          { key: "taskCount", label: "Tasks", align: "right" as const },
                          {
                              key: "system.cpuUsage",
                              label: "CPU / Memory",
                              render: runnerLoadCell,
                          },
                      ]
                    : []),
                ...(phone
                    ? []
                    : [
                          {
                              key: "lastSeenAt",
                              label: "Last seen",
                              width: "160px",
                              render: runnerLastSeenCell,
                          },
                      ]),
            ]}
            data={onlineFirst}
            onRowClick={(row) => rowLinks[row.id]?.click()}
            selectable={wide && !!onDelete}
            bind:selectedRows
            stickyHeader
            showHeader={!phone}
            loading={isListLoading || loading}
            emptyState={runners.length === 0 && pages.index === 0 && !filtering
                ? runnersEmpty
                : undefined}
            emptyMessage="No runners match your filters."
        >
            {#snippet rowAction(row)}
                {@render runnerAction(row)}
            {/snippet}
        </DataGrid>
    </div>

    <AlertDialog
        bind:open={listConfirmOpen}
        title={listToDeleteIds.length === 1
            ? `Delete runner ${listToDeleteIds[0]}?`
            : `Delete ${listToDeleteIds.length} runners?`}
        confirmLabel="Delete"
        onConfirm={handleConfirmDelete}
    >
        <div class="text-on-surface-muted">
            {#if listToDeleteIds.length === 1}
                Delete runner <strong>{listToDeleteIds[0]}</strong>? This also permanently deletes
                its tasks, schedules and runs. To pause it instead, disable it.
            {:else}
                Delete <strong>{listToDeleteIds.length} runners</strong>? This also permanently
                deletes their tasks, schedules and runs. To pause a runner instead, disable it.
            {/if}
        </div>
    </AlertDialog>

    {#if onRotateTokens}
        <RotateTokensDialog bind:this={rotateDialog} onRotate={rotateTokens} />
    {/if}
</PageContainer>

{#snippet runnersEmpty()}
    <EmptyState
        icon={Server}
        title="No runners yet"
        description="A runner is the RunWisp daemon on one of your machines. Connect one to start running tasks."
    >
        {#snippet actions()}
            {#if onCreate}
                <Button variant="primary" onclick={onCreate}>
                    {#snippet icon()}<Plus size={16} />{/snippet}
                    Connect runner
                </Button>
            {/if}
        {/snippet}
    </EmptyState>
{/snippet}
