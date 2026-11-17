<script lang="ts">
    import { savedPageSize } from "../../utils/page-size.js";
    import { untrack } from "svelte";
    import {
        Dropdown,
        Button,
        StatusDot,
        TickingNow,
        PageContainer,
        PageHeader,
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
    import CursorPager from "../crud/CursorPager.svelte";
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
    const onlineFirst = $derived(
        [...runners].sort(
            (a: Runner, b: Runner) => Number(b.status === "active") - Number(a.status === "active"),
        ),
    );
</script>

