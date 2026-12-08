<!--
  Org-wide log search: one query over every runner's local logs and the
  station's stored logs. The host owns the stream (it opens it when `filters`
  changes and feeds `results`), so this stays presentation only: the form,
  a progress chip per source, and the hits grouped by run, each line linking
  to the run's log at that line.
-->
<script lang="ts">
    import PageTitle from "../PageTitle.svelte";
    import { onMount, untrack } from "svelte";
    import { LoaderCircle, Lock, Search, SearchX, TextSearch } from "@lucide/svelte";
    import {
        Alert,
        Badge,
        Button,
        Card,
        Checkbox,
        EmptyState,
        Input,
        Link,
        PageContainer,
        Progress,
        Select,
        formatBytes,
        formatDuration,
    } from "@runwisp/ui";
    import type { SelectOption } from "@runwisp/ui/components/Select.svelte";
    import { plural, taskRef } from "@runwisp/station-common";
    import LogSearchRunCard from "./LogSearchRunCard.svelte";
    import { termPattern } from "./search-view.js";
    import type {
        LogSearchRange,
        LogSearchResults,
        LogSearchSource,
        OrgLogSearchFilters,
    } from "./types.js";

    interface Props {
        /** The search on show (the URL's); the form starts from it. */
        filters: OrgLogSearchFilters;
        results: LogSearchResults;
        /** Searches behind the task and runner pickers. */
        searchTasks: (query: string) => Promise<SelectOption[]>;
        searchRunners: (query: string) => Promise<SelectOption[]>;
        onSearch: (filters: OrgLogSearchFilters) => void;
        /** Stops the search on show, keeping what it found. */
        onStop?: () => void;
        /** Load the next page of matches (results.next). */
        onMore?: () => void;
    }

    let { filters, results, searchTasks, searchRunners, onSearch, onStop, onMore }: Props =
        $props();

    // Asks for the next page while the end of the list is in view. The
    // sentinel is drawn anew after each page, so one still in view asks again.
    function whenVisible(node: HTMLElement) {
        const io = new IntersectionObserver(
            (entries) => {
                if (entries.some((e) => e.isIntersecting)) onMore?.();
            },
            { rootMargin: "600px" },
        );
        io.observe(node);
        return { destroy: () => io.disconnect() };
    }

    // The form, reseeded whenever the search on show changes.
    let draft = $state<OrgLogSearchFilters>(untrack(() => ({ ...filters })));
    let fromText = $state("");
    let toText = $state("");
    $effect.pre(() => {
        const f = filters;
        untrack(() => {
            draft = { ...f };
            fromText = localInput(f.from);
            toText = localInput(f.to);
        });
    });

    // <input type="datetime-local"> speaks local wall time without a zone.
    function localInput(ms: number | undefined): string {
        if (ms === undefined) return "";
        const d = new Date(ms);
        return new Date(ms - d.getTimezoneOffset() * 60_000).toISOString().slice(0, 16);
    }
    function fromLocalInput(s: string): number | undefined {
        const ms = s ? new Date(s).getTime() : NaN;
        return Number.isFinite(ms) ? ms : undefined;
    }

    function submit(e?: SubmitEvent) {
        e?.preventDefault();
        const q = draft.q.trim();
        if (!q) return;
        const custom = draft.range === "custom";
        onSearch({
            ...draft,
            q,
            from: custom ? fromLocalInput(fromText) : undefined,
            to: custom ? fromLocalInput(toText) : undefined,
        });
    }

    // A filter change reruns a search already on show; before the first
    // search it only sets up the next one.
    function refilter(patch: Partial<OrgLogSearchFilters>) {
        draft = { ...draft, ...patch };
        if (results.status !== "idle") submit();
    }

    const RANGES: SelectOption[] = [
        { value: "any", label: "Any time" },
        { value: "1h", label: "Last hour" },
        { value: "24h", label: "Last 24 hours" },
        { value: "7d", label: "Last 7 days" },
        { value: "30d", label: "Last 30 days" },
        { value: "custom", label: "Custom range" },
    ];

    // The task and runner pickers: each search answers with its options; only
    // the newest answer lands. The picked one stays listed so the trigger
    // keeps its label.
    let options = $state<Record<"task" | "runner", SelectOption[]>>({ task: [], runner: [] });
    const seq = { task: 0, runner: 0 };
    async function pickerSearch(kind: "task" | "runner", q: string) {
        const mine = ++seq[kind];
        const found = await (kind === "task" ? searchTasks(q) : searchRunners(q));
        if (mine !== seq[kind]) return;
        const picked = draft[kind];
        const all = { value: "", label: kind === "task" ? "All tasks" : "All runners" };
        const kept =
            picked && !found.some((o) => o.value === picked)
                ? [options[kind].find((o) => o.value === picked) ?? pickedOption(kind, picked)]
                : [];
        options[kind] = [all, ...kept, ...found];
    }
    function pickedOption(kind: "task" | "runner", id: string): SelectOption {
        const run = kind === "task" ? results.runs.find((r) => r.taskId === id) : undefined;
        return { value: id, label: run ? taskRef(run.runnerId, run.taskName) : id };
    }
    onMount(() => {
        void pickerSearch("task", "");
        void pickerSearch("runner", "");
    });

    // Highlight what the search on show asked for, not what's being typed.
    const pattern = $derived(termPattern(results.widened?.to ?? filters.q, filters.caseSensitive));
    const TONE = {
        searching: "info",
        done: "success",
        not_searched: "default",
        timeout: "warning",
        error: "danger",
        unavailable: "default",
    } as const;

    function runs(s: LogSearchSource): string {
        const { runsScanned, runsTotal } = s.progress;
        return runsTotal > 0 ? `${String(runsScanned)}/${String(runsTotal)} runs` : "";
    }

    function notSearched(reason: string | undefined): [short: string, long: string] {
        if (reason === "offline") return ["offline", "Not searched: the runner is offline."];
        if (reason === "unsupported") {
            return [
                "daemon too old",
                "Not searched: its daemon is too old to search logs. Upgrade runwisp on its host.",
            ];
        }
        return ["not searched", `Not searched: ${reason ?? "no reason given"}.`];
    }

    function days(s: LogSearchSource): string {
        const d = s.days;
        return d && d.total > 0 ? `${String(d.scanned)}/${String(d.total)} days` : "";
    }

    function chipDetail(s: LogSearchSource): string {
        switch (s.state) {
            case "searching":
                return [days(s), runs(s)].filter(Boolean).join(" · ") || "searching";
            case "done":
                return runs(s) || "nothing to search";
            case "not_searched":
                return notSearched(s.reason)[0];
            case "timeout":
                return `timed out${runs(s) ? ` at ${runs(s)}` : ""}`;
            default:
                return "failed";
        }
    }

    function chipTooltip(s: LogSearchSource): string {
        switch (s.state) {
            case "not_searched":
                return notSearched(s.reason)[1];
            case "timeout":
                return "Didn't finish in time; the matches found so far are shown.";
            case "error":
                return s.reason ?? "The search failed.";
            default:
                return `${formatBytes(s.progress.bytesScanned)} scanned`;
        }
    }

    const notSearchedCount = $derived(
        results.runners.filter((s) => s.state === "not_searched").length,
    );
    const storedLocked = $derived(results.index?.state === "unavailable");

    // How far the whole search is: the share done of the source furthest
    // behind, as it decides when the search ends. A runner's share is its
    // runs; the stored logs' is their days.
    function share(s: LogSearchSource): number {
        if (s.state !== "searching") return 1;
        const [done, total] = s.days
            ? [s.days.scanned, s.days.total]
            : [s.progress.runsScanned, s.progress.runsTotal];
        return total > 0 ? Math.min(done / total, 1) : 0;
    }
    const percent = $derived(
        100 *
            Math.min(
                1,
                ...[...results.runners, ...(results.index ? [results.index] : [])].map(share),
            ),
    );

    // A ticking clock while searching. Keyed on the derived flag, so the
    // stream's frames don't restart it.
    const searching = $derived(results.status === "searching");
    let elapsed = $state(0);
    $effect(() => {
        if (!searching) return;
        const start = performance.now();
        elapsed = 0;
        const t = setInterval(() => (elapsed = performance.now() - start), 100);
        return () => clearInterval(t);
    });
</script>

<PageContainer>
    <PageTitle title="Log search" />

    <Card class="mb-4">
        <form class="flex flex-col gap-3" onsubmit={submit}>
            <div class="flex items-start gap-2">
                <div class="min-w-0 flex-1">
                    <Input
                        size="sm"
                        aria-label="Search query"
                        placeholder="*Exception, &quot;connection refused&quot;, a1b2c3d*…"
                        bind:value={draft.q}
                        error={results.invalid ? results.error : undefined}
                        autofocus
                    >
                        {#snippet leadingIcon()}
                            <Search size={16} />
                        {/snippet}
                    </Input>
                </div>
                <Button type="submit" variant="primary" size="sm" disabled={!draft.q.trim()}>
                    Search
                </Button>
                {#if results.status === "searching" && onStop}
                    <Button type="button" variant="secondary" size="sm" onclick={onStop}>
                        Stop
                    </Button>
                {/if}
            </div>
            <div class="flex flex-wrap items-center gap-2">
                <div class="w-56">
                    <Select
                        size="sm"
                        value={draft.task}
                        options={options.task}
                        searchable
                        onsearch={(q) => pickerSearch("task", q)}
                        onchange={(v) => refilter({ task: String(v ?? "") })}
                        placeholder="All tasks"
                    />
                </div>
                <div class="w-44">
                    <Select
                        size="sm"
                        value={draft.runner}
                        options={options.runner}
                        searchable
                        onsearch={(q) => pickerSearch("runner", q)}
                        onchange={(v) => refilter({ runner: String(v ?? "") })}
                        placeholder="All runners"
                    />
                </div>
                <div class="w-40">
                    <Select
                        size="sm"
                        value={draft.range}
                        options={RANGES}
                        onchange={(v) => {
                            if (v === "custom") draft.range = "custom";
                            else refilter({ range: v as LogSearchRange });
                        }}
                    />
                </div>
                {#if draft.range === "custom"}
                    <Input
                        size="sm"
                        type="datetime-local"
                        aria-label="Runs active from"
                        bind:value={fromText}
                        onchange={() => refilter({})}
                    />
                    <span class="text-on-surface-muted text-xs">to</span>
                    <Input
                        size="sm"
                        type="datetime-local"
                        aria-label="Runs active until"
                        bind:value={toText}
                        onchange={() => refilter({})}
                    />
                {/if}
                <Checkbox
                    size="sm"
                    label="Case sensitive"
                    class="ml-1"
                    checked={draft.caseSensitive}
                    onchange={(e) => refilter({ caseSensitive: e.currentTarget.checked })}
                />
            </div>
            <!-- The syntax helps until a search finds something; then the
                 results need the room. -->
            {#if results.hitCount === 0 && results.status !== "searching"}
                <p class="text-on-surface-faint text-xs leading-5">
                    Terms match whole words, all on one line: <code class="text-on-surface-muted"
                        >timeout</code
                    >
                    won't find <code class="text-on-surface-muted">timeouts</code>.
                    <code class="text-on-surface-muted">*</code> matches anything:
                    <code class="text-on-surface-muted">*Exception</code>,
                    <code class="text-on-surface-muted">a1b2c3d*</code>. Quotes keep spaces:
                    <code class="text-on-surface-muted">"connection refused"</code>. A query needs a
                    word of 3 or more letters or digits.
                    <Link href="/docs/log-search">More about search</Link>
                </p>
            {/if}
        </form>
    </Card>

    {#if results.status !== "idle" && !results.invalid}
        <div class="mb-4 flex flex-col gap-2">
            <div class="flex flex-wrap items-center gap-1.5">
                {#each results.runners as s (s.runnerId ?? "")}
                    <Badge
                        size="sm"
                        variant={TONE[s.state]}
                        loading={s.state === "searching"}
                        tooltip={chipTooltip(s)}
                    >
                        {s.name ?? "Runners"}
                        <span class="opacity-75">· {chipDetail(s)}</span>
                    </Badge>
                {/each}
                {#if results.index && !storedLocked}
                    <Badge
                        size="sm"
                        variant={TONE[results.index.state]}
                        loading={results.index.state === "searching"}
                        tooltip={chipTooltip(results.index)}
                    >
                        Stored logs
                        <span class="opacity-75">· {chipDetail(results.index)}</span>
                    </Badge>
                {/if}
                <span class="text-on-surface-muted ml-auto text-xs">
                    {#if results.status === "searching"}
                        Searching… {plural(results.hitCount, "match", "matches")} so far ·
                        {Math.floor(percent)}% · {(elapsed / 1000).toFixed(1)} s
                    {:else}
                        {plural(results.hitCount, "match", "matches")} in
                        {plural(results.runs.length, "run", "runs")}{results.elapsedMs !== undefined
                            ? ` · ${formatDuration(results.elapsedMs)}`
                            : ""}
                    {/if}
                </span>
            </div>
            {#if results.status === "searching"}
                <Progress size="sm" value={percent} />
            {/if}
            {#if storedLocked}
                <div
                    class="border-outline-faint bg-surface-sunken text-on-surface-muted flex items-center gap-2 rounded-[3px] border px-3 py-2 text-sm"
                >
                    <Lock size={14} class="shrink-0" />
                    Search of stored logs isn't enabled for this organization.
                </div>
            {/if}
            {#if results.status === "failed"}
                <Alert variant="danger" title="Search failed">
                    {results.error}
                    {#snippet actions()}
                        <Button size="sm" variant="secondary" onclick={() => onSearch(filters)}>
                            Search again
                        </Button>
                    {/snippet}
                </Alert>
            {/if}
            {#if results.widened && (results.status === "searching" || results.hitCount > 0)}
                <p class="text-on-surface-muted text-sm">
                    <code class="text-on-surface">{results.widened.from}</code> found nothing,
                    {results.status === "searching" ? "looking for" : "showing matches for"}
                    <code class="text-on-surface">{results.widened.to}</code> instead.
                </p>
            {/if}
            {#if results.stopped}
                <Alert variant="info">
                    Stopped. Showing the {plural(results.hitCount, "match", "matches")} found until then.
                </Alert>
            {:else if results.truncated && !results.next}
                <Alert variant="info">
                    Showing the first {plural(results.hitCount, "result", "results")}. Narrow the
                    search to see the rest.
                </Alert>
            {/if}
        </div>
    {/if}

    {#if results.runs.length > 0}
        <ul class="flex flex-col gap-3">
            {#each results.runs as run (run.runId)}
                <LogSearchRunCard {run} {pattern} />
            {/each}
        </ul>
        {#if results.loadingMore}
            <div class="text-on-surface-muted flex items-center justify-center gap-2 py-4 text-sm">
                <LoaderCircle size={14} class="animate-spin" /> Loading more matches…
            </div>
        {:else if results.next && results.status === "done"}
            <div use:whenVisible class="h-px"></div>
        {/if}
    {:else if results.status === "done"}
        <EmptyState
            icon={SearchX}
            title={results.widened
                ? `No matches for ${results.widened.from} or ${results.widened.to}`
                : "No matches"}
            description={notSearchedCount > 0
                ? `${plural(notSearchedCount, "runner wasn't", "runners weren't")} searched, so their logs may still hold matches.`
                : "Try fewer terms, a * wildcard, or a wider time range."}
        />
    {:else if results.status === "idle"}
        <EmptyState
            icon={TextSearch}
            title="Search logs across runs"
            description="Type a query and press Enter to search the logs of every run you can see."
        />
    {/if}
</PageContainer>
