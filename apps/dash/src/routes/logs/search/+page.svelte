<script lang="ts" module>
    import type { LogSearchResults as Results } from "@runwisp/station-ui";

    // Searches left for a hit, by snapshot key: back or forward to one shows
    // its results (extra pages included) as they were, instead of running it
    // again. Module-level, as it outlives the page; a reload starts afresh.
    // eslint-disable-next-line svelte/prefer-svelte-reactivity -- never rendered
    const kept = new Map<string, Results>();
    let keptSeq = 0;
</script>

<script lang="ts">
    import { goto, snapshot } from "$app/navigation";
    import { page } from "$app/state";
    import RequireOrg from "#lib/components/RequireOrg.svelte";
    import { searchRunnerOptions, searchTaskOptions } from "#lib/list-pages.js";
    import {
        idleLogSearch,
        logSearchHref,
        moreLogSearch,
        readLogSearch,
        startLogSearch,
    } from "#lib/log-search.js";
    import {
        OrgLogSearch,
        type LogSearchResults,
        type OrgLogSearchFilters,
    } from "@runwisp/station-ui";
    import type { PageData } from "./$types";

    let { data }: { data: PageData } = $props();
    let user = $derived(data.user);
    let orgId = $derived(user?.activeOrgId ?? "");

    // The URL is the search: a shared or reloaded link runs it again.
    let search = $derived(page.url.search);
    let filters = $derived(readLogSearch(new URLSearchParams(search)));
    let results = $state.raw<LogSearchResults>(idleLogSearch);
    // Bumped to run the search on show again, when the URL stays the same.
    let rerun = $state(0);

    // One stream per search. A new search, leaving the page or switching org
    // closes the old one, which cancels it on the runners.
    $effect(() => {
        void rerun;
        if (!orgId || !filters.q.trim()) {
            results = idleLogSearch;
            return;
        }
        const close = startLogSearch(orgId, filters, (r) => (results = r));
        cancel = () => {
            close();
            closeMore();
        };
        stop = () => {
            close();
            results = { ...results, status: "done", stopped: true };
        };
        return () => {
            close();
            closeMore();
        };
    });
    let stop = $state<() => void>(() => {});
    let closeMore = () => {};
    let cancel = () => {};

    // Only a finished search is kept: one still streaming reruns on return.
    snapshot<string>({
        capture: () => {
            if (results.status !== "done" || results.loadingMore) return "";
            const key = `${Date.now()}-${++keptSeq}`;
            kept.set(key, results);
            // A handful of steps back is all anyone walks.
            if (kept.size > 10) kept.delete(kept.keys().next().value!);
            return key;
        },
        restore: (key) => {
            const r = kept.get(key);
            if (!r) return;
            cancel();
            results = r;
        },
    });

    // The next page of stored logs, as the end of the list scrolls into view.
    function onMore() {
        if (results.status !== "done" || !results.next || results.loadingMore) return;
        closeMore = moreLogSearch(orgId, filters, results, (r) => (results = r));
    }

    function onSearch(f: OrgLogSearchFilters) {
        const href = logSearchHref(f);
        if (href === page.url.pathname + page.url.search) rerun++;
        else void goto(href, { reset: false });
    }
</script>

<RequireOrg {user}>
    <OrgLogSearch
        {filters}
        {results}
        searchTasks={(q) => searchTaskOptions(orgId, q)}
        searchRunners={(q) => searchRunnerOptions(orgId, q)}
        {onSearch}
        {onMore}
        onStop={() => stop()}
    />
</RequireOrg>
