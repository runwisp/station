<script lang="ts">
    import { savedPageSize } from "../../utils/page-size.js";
    import { untrack } from "svelte";
    import { MediaQuery } from "svelte/reactivity";
    import { Clock, Timer, Trash } from "@lucide/svelte";
    import { formatRelativeTime, TickingNow } from "@runwisp/ui";
    import {
        DataGrid,
        FilterBar,
        type FilterField,
        type FilterValues,
        isBlank,
        seedValues,
    } from "@runwisp/ui";
    import type { SelectOption } from "@runwisp/ui/components/Select.svelte";
    import TaskRef from "./TaskRef.svelte";
    import RunBulkBar from "./RunBulkBar.svelte";
    import RunScopeFilters from "./RunScopeFilters.svelte";
    import CursorPager from "../crud/CursorPager.svelte";
    import type { CursorPages } from "../../utils/cursor-pages.svelte.js";
    import type { TaskRun, RunQuery, RunBulkOp } from "./types.js";
    import { formatDuration, formatFullDateTime } from "@runwisp/ui/utils/format.js";
    import { RUN_STATUS, TRIGGER_DISPLAY, triggerLabel } from "./status-display.js";
    import { STATION_RUN_STATUSES, runNumber } from "@runwisp/station-common";

    interface Props {
        runs?: TaskRun[];
        /** Where the host stands in the paged list; it loads the page on screen. */
        pages: CursorPages;
        loading?: boolean;
        // Seeds the filter/sort/page from the host's initial (URL) query.
        initialQuery?: RunQuery;
        onQueryChange?: (query: RunQuery) => void;
        onRowClick?: (run: TaskRun) => void;
        // Bulk run ops are enabled only when onBulk is provided (task detail).
        // It performs the op server-side and refetches; resolves so the bar can
        // clear its selection. The runner-detail view omits it.
        onBulk?: (op: RunBulkOp, ids: string[]) => Promise<void>;
        /** The bulk ops the viewer may run (each needs its own permission); all by default. */
        bulkOps?: RunBulkOp[];
        /**
         * A service's runs: the daemon restarts its instances, so Rerun (never
         * allowed for a service) and Stop (the instance comes straight back)
         * are left out of the bulk bar.
         */
        service?: boolean;
        // Org-wide mode (the Runs page): adds the Task column and task/runner
        // filters, each a picker that searches on the station (option values
        // are ids).
        scope?: {
            searchTasks: (query: string) => Promise<SelectOption[]>;
            searchRunners: (query: string) => Promise<SelectOption[]>;
        };
        // Next-step hint under "No runs yet" (unfiltered, not trash).
        emptyHint?: string;
        // Where the run page's breadcrumb leads back to (?from=), when the
        // list isn't on the task page itself.
        from?: "runs" | "runner";
    }

    let {
        runs = [],
        pages,
        loading = false,
        initialQuery,
        onQueryChange,
        onRowClick,
        onBulk,
        bulkOps = ["rerun", "cancel", "delete", "restore"],
        service = false,
        scope,
        emptyHint,
        from,
    }: Props = $props();
    const runHref = (run: TaskRun) =>
        run.taskId
            ? `/tasks/${run.taskId}/runs/${run.id}${from ? `?from=${from}` : ""}`
            : undefined;

    // Ticks the relative times without a refetch.
    const clock = new TickingNow(1000);
    $effect(() => clock.start());

    // Phones get a narrow table: time, the task (org-wide) and a status dot.
    const wide = new MediaQuery("min-width: 640px");

    // Bulk ops + the Deleted filter are one capability, gated on the parent
    // wiring onBulk (task detail only; runner detail omits it).
    const bulkEnabled = $derived(!!onBulk && bulkOps.length > 0);
    const allowed = (op: RunBulkOp) => bulkOps.includes(op);

    let selectedRows = $state<TaskRun[]>([]);

    // From the canonical status list, so the filter offers every status a run
    // can have.
    const statusOptions: SelectOption[] = [
        { value: "", label: "All statuses" },
        ...STATION_RUN_STATUSES.map((s) => ({ value: s, label: RUN_STATUS[s].label })),
    ];

    const triggerOptions: SelectOption[] = [
        { value: "", label: "All triggers" },
        { value: "schedule", label: "Scheduled" },
        { value: "manual", label: "Manual" },
        { value: "success", label: "On success" },
        { value: "failure", label: "On failure" },
        { value: "service", label: "Service" },
    ];

    const deletedOptions: SelectOption[] = [
        { value: "", label: "Not deleted" },
        { value: "true", label: "Deleted" },
    ];

    // One declarative filter spec drives FilterBar, identical to every other
    // table. `startedAt` is a date range (-> startedAtFrom/startedAtTo). Status
    // stays inline; the rest collapse into the "Filters" popover. Deleted only
    // appears where bulk ops are wired (task detail), the same gate the
    // Restore/Re-run/Cancel/Delete row actions use, so runner-detail (no
    // onBulk) never offers a trash view it can't act on.
    const filterFields = $derived<FilterField[]>([
        { type: "select", key: "status", label: "Status", options: statusOptions, primary: true },
        { type: "select", key: "trigger", label: "Trigger", options: triggerOptions },
        { type: "number", key: "exitCode", label: "Exit code", placeholder: "Exit code" },
        { type: "daterange", key: "startedAt", label: "Date" },
        ...(bulkEnabled && allowed("restore")
            ? [
                  {
                      type: "select",
                      key: "deleted",
                      label: "Deleted",
                      options: deletedOptions,
                  } as FilterField,
              ]
            : []),
    ]);

    // Seed once from the host's initial (URL) query.
    const iq = untrack(() => initialQuery);
    let filterValues = $state<FilterValues>(
        seedValues(
            untrack(() => filterFields),
            {
                status: iq?.status ?? "",
                trigger: iq?.trigger ?? "",
                exitCode: iq?.exitCode?.toString() ?? "",
                startedAtFrom: iq?.dateFrom ?? "",
                startedAtTo: iq?.dateTo ?? "",
                deleted: iq?.deleted ? "true" : "",
            },
        ),
    );
    // Outside filterValues: FilterBar has no searching picker for them.
    let taskFilter = $state(iq?.taskId ?? "");
    let runnerFilter = $state(iq?.runnerId ?? "");
    let sortKey = $state<RunQuery["sortKey"]>(iq?.sortKey ?? "startedAt");
    let sortDirection = $state<"asc" | "desc">(iq?.sortDirection ?? "desc");
    let pageSize = $state(iq?.pageSize ?? savedPageSize());
    // Time and Duration sort on the station; a click flips the direction,
    // newest or longest first on a new column.
    function handleSort(key: string) {
        if (key === sortKey) {
            sortDirection = sortDirection === "asc" ? "desc" : "asc";
        } else {
            sortKey = key as RunQuery["sortKey"];
            sortDirection = "desc";
        }
    }

    // The Deleted filter doubles as the trash/history view switch: row
    // actions (Restore vs Re-run/Cancel/Delete) and columns (Deleted vs
    // Duration) key off it.
    const trashView = $derived(filterValues.deleted === "true");

