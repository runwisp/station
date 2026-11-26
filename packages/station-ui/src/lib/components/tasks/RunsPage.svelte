<!--
  Org-wide Runs page: every run across all tasks and runners, with
  the same filter/sort/pagination/bulk behavior as the per-task and per-runner
  history (it is the same RunHistory table in its org-wide `scope` mode).
-->

<script lang="ts">
    import { Card, PageContainer, PageHeader } from "@runwisp/ui";
    import type { SelectOption } from "@runwisp/ui/components/Select.svelte";
    import RunHistory from "./RunHistory.svelte";
    import type { RunBulkOp, RunQuery, TaskRun } from "./types.js";
    import type { CursorPages } from "../../utils/cursor-pages.svelte.js";

    interface Props {
        runs: TaskRun[];
        pages: CursorPages;
        loading?: boolean;
        /** Searches behind the task and runner filter pickers. */
        searchTasks: (query: string) => Promise<SelectOption[]>;
        searchRunners: (query: string) => Promise<SelectOption[]>;
        initialQuery?: RunQuery;
        onQueryChange?: (query: RunQuery) => void;
        onRowClick?: (run: TaskRun) => void;
        onBulk?: (op: RunBulkOp, ids: string[]) => Promise<void>;
        bulkOps?: RunBulkOp[];
    }

    let {
        runs,
        pages,
        loading = false,
        searchTasks,
        searchRunners,
        initialQuery,
        onQueryChange,
        onRowClick,
        onBulk,
        bulkOps,
    }: Props = $props();
</script>

<PageContainer>
    <PageHeader class="mb-6" title="Runs" subtitle="Every run across all tasks and runners." />
    <Card padding="none">
        <RunHistory
            {runs}
            {pages}
            {loading}
            {initialQuery}
            {onQueryChange}
            {onRowClick}
            {onBulk}
            {bulkOps}
            scope={{ searchTasks, searchRunners }}
            from="runs"
            emptyHint="Runs show up here when a task runs, on its schedule or via Run now."
        />
    </Card>
</PageContainer>
