<script lang="ts">
    import { goto } from "$app/navigation";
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
