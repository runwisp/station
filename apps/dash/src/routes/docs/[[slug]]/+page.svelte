<!--
  The built-in docs. Public: signed out it renders on its own with a sign-in
  link; signed in, the root layout wraps it in the app shell.
-->
<script lang="ts">
    import { page } from "$app/state";
    import { tick } from "svelte";
    import { Card, LinkButton, Logo } from "@runwisp/ui";
    import { publishTrail } from "@runwisp/station-ui";
    import { docPages, docSections, docToc, renderDoc } from "#lib/docs.js";
    import type { PageData } from "./$types";
    import DocsSearch from "./DocsSearch.svelte";

    let { data }: { data: PageData } = $props();

    const html = $derived(data.doc.plain ? "" : renderDoc(data.doc));
    const toc = $derived(docToc(data.doc));
    const section = $derived(docSections.find((s) => s.pages.includes(data.doc))?.title);
    const index = $derived(docPages.indexOf(data.doc));
    const prev = $derived(docPages[index - 1]);
    const next = $derived(docPages[index + 1]);
    const signedOut = $derived(!page.data.user?.activeOrgId);

    // Signed in, the app shell's top bar names the page.
    publishTrail(() =>
        index === 0
            ? [{ label: "Docs" }]
            : [{ label: "Docs", href: "/docs" }, { label: data.doc.title }],
    );

    // Deep links (#first-boot) land before the page renders the markdown, and
    // before the web fonts: their swap reflows the text above the heading and
    // pushes it out of view, so scroll again once they're in. (The first scroll
    // lays the page out, which is what starts the font loads fonts.ready waits on.)
    // Same for the screenshots above it, which take no space until they load.
    $effect(() => {
        void html;
        const id = decodeURIComponent(page.url.hash.slice(1));
        const scroll = () => document.getElementById(id)?.scrollIntoView();
        if (id)
            tick()
                .then(scroll)
                .then(() =>
                    Promise.allSettled([
                        document.fonts.ready,
                        ...[...document.querySelectorAll<HTMLImageElement>(".doc img")].map((i) =>
                            i.decode(),
                        ),
                    ]),
                )
                .then(scroll);
    });
</script>

<svelte:head>
    <title>{data.doc.title} · RunWisp Station docs</title>
</svelte:head>

{#snippet docsIndex()}
    {#each docSections as s (s.title)}
        <div>
            <p class="eyebrow px-3 pb-2">{s.title}</p>
            <ul class="flex flex-col">
                {#each s.pages as p (p.slug)}
                    {@const active = p.slug === data.doc.slug}
                    <li>
                        <a
                            href="/docs/{p.slug}"
                            aria-current={active ? "page" : undefined}
                            class="block rounded-[3px] px-3 py-1.5 text-sm {active
                                ? 'font-medium text-primary-soft-text bevel-primary'
                                : 'text-on-surface-muted hover:text-on-surface hover:bevel-neutral'}"
                            >{p.title}</a
                        >
                    </li>
                {/each}
            </ul>
        </div>
    {/each}
{/snippet}

{#if signedOut}
    <header class="sticky top-0 z-10 flex items-center gap-4 border-b frost px-6 py-3">
        <a
            href="/docs"
            class="flex shrink-0 items-center gap-2 font-mono font-bold text-on-surface"
        >
            <Logo size="md" /> <span class="max-sm:sr-only">Station docs</span>
        </a>
        <div class="flex min-w-0 flex-1 justify-center">
            <DocsSearch class="w-full max-w-md" />
        </div>
        <LinkButton variant="secondary" size="sm" href="/login">Sign in</LinkButton>
    </header>
{/if}

<div class="mx-auto flex max-w-7xl flex-col gap-6 p-4 sm:p-6 lg:flex-row lg:gap-8">
    <nav
        class="flex shrink-0 flex-col gap-5 lg:sticky lg:top-6 lg:max-h-[calc(100vh-3rem)] lg:w-56 lg:self-start lg:overflow-y-auto lg:py-2"
        aria-label="Docs"
    >
        {#if !signedOut}<DocsSearch class="mx-3" />{/if}
        <!-- On a phone the index folds away above the page; opening a page folds it again. -->
        {#key data.doc.slug}
            <details class="mx-3 lg:hidden">
                <summary class="cursor-pointer py-1.5 text-sm font-medium text-on-surface"
                    >All pages</summary
                >
                <div class="-mx-3 flex flex-col gap-5 pt-4">{@render docsIndex()}</div>
            </details>
        {/key}
        <div class="flex flex-col gap-5 max-lg:hidden">{@render docsIndex()}</div>
        {#if signedOut}
            <a
                href="/api-docs/"
                class="mx-3 flex items-center justify-between rounded-[3px] border border-outline bg-surface-raised px-3 py-2 font-mono text-xs text-on-surface-muted shadow-xs hover:border-primary hover:text-primary"
                >API reference <span aria-hidden="true">↗</span></a
            >
        {/if}
    </nav>

    <main class="flex min-w-0 flex-1 gap-8">
        <article class="min-w-0 flex-1">
            <Card padding="none" bodyClass="px-5 py-8 sm:px-10 sm:py-10 lg:px-14">
                {#if section}<p class="eyebrow mb-3">{section}</p>{/if}
                {#if data.doc.plain}
                    <h1 class="doc-title">{data.doc.title}</h1>
                    <pre
                        class="mt-8 overflow-x-auto font-mono text-xs whitespace-pre-wrap text-on-surface">{data
                            .doc.source}</pre>
                {:else}
                    <div class="doc">
                        <!-- eslint-disable-next-line svelte/no-at-html-tags -- our own compiled-in docs -->
                        {@html html}
                    </div>
                {/if}

                {#if prev || next}
                    <div class="mt-14 grid gap-3 border-t border-outline pt-6 sm:grid-cols-2">
                        {#if prev}
                            <a href="/docs/{prev.slug}" class="pager">
                                <span class="eyebrow text-on-surface-faint">← Previous</span>
                                <span class="font-mono font-semibold text-on-surface"
                                    >{prev.title}</span
                                >
                            </a>
                        {:else}<span></span>{/if}
                        {#if next}
                            <a href="/docs/{next.slug}" class="pager sm:text-right">
                                <span class="eyebrow text-on-surface-faint">Next →</span>
                                <span class="font-mono font-semibold text-on-surface"
                                    >{next.title}</span
                                >
                            </a>
                        {/if}
                    </div>
                {/if}
            </Card>
        </article>

        {#if toc.length > 1}
            <aside
                class="hidden w-52 shrink-0 self-start xl:sticky xl:top-6 xl:block xl:py-2"
                aria-label="On this page"
            >
                <p class="eyebrow pb-2">On this page</p>
                <ul class="-mx-2 flex flex-col text-sm">
                    {#each toc as h (h.id)}
                        <li>
                            <a
                                href="#{h.id}"
                                class="block rounded-[3px] px-2 py-1 text-on-surface-muted hover:text-on-surface hover:bevel-neutral"
                            >
                                <!-- eslint-disable-next-line svelte/no-at-html-tags -- headings of our own docs -->
                                {@html h.html}
                            </a>
                        </li>
                    {/each}
                </ul>
            </aside>
        {/if}
    </main>
</div>

<style>
    .eyebrow {
        font-family: var(--rw-font-mono);
        font-size: 11px;
        font-weight: 600;
        letter-spacing: 0.16em;
        text-transform: uppercase;
        color: var(--rw-primary);
    }
    .pager {
        display: flex;
        flex-direction: column;
        gap: 4px;
        border: 1px solid var(--rw-outline);
        border-radius: 3px;
        padding: 12px 16px;
    }
    .pager:hover {
        border-color: var(--rw-primary);
    }
    aside :global(code) {
        font-family: var(--rw-font-mono);
        font-size: 0.9em;
    }

    /* The rendered markdown. Plain CSS rather than the typography plugin: the
       brand's mono headings, dark terminal code blocks and teal code chips. */
    .doc-title,
    .doc :global(h1) {
        margin: 0 0 0.6em;
        font-family: var(--rw-font-mono);
        font-size: 2.1rem;
        font-weight: 800;
        line-height: 1.15;
        letter-spacing: -0.03em;
        color: var(--rw-on-surface);
        text-wrap: balance;
    }
    .doc {
        font-size: 16px;
        line-height: 1.7;
        color: var(--rw-on-surface);
    }
    .doc :global(:is(h2, h3, h4)) {
        font-family: var(--rw-font-mono);
        color: var(--rw-on-surface);
        letter-spacing: -0.02em;
        scroll-margin-top: 1.5rem;
        text-wrap: balance;
    }
    .doc :global(h2) {
        margin: 2.6em 0 0.8em;
        padding-top: 1.2em;
        border-top: 1px solid var(--rw-outline);
        font-size: 1.45rem;
        font-weight: 800;
        line-height: 1.25;
    }
    .doc :global(h1 + h2),
    .doc :global(h1 + p + h2) {
        border-top: 0;
        padding-top: 0;
    }
    .doc :global(h3) {
        margin: 2em 0 0.6em;
        font-size: 1.1rem;
        font-weight: 700;
    }
    .doc :global(h4) {
        margin: 1.6em 0 0.5em;
        font-size: 0.95rem;
        font-weight: 700;
    }
    .doc :global(:is(h2, h3, h4) code) {
        font-size: 0.9em;
    }
    .doc :global(p),
    .doc :global(:is(ul, ol)) {
        margin: 1em 0;
    }
    .doc :global(:is(ul, ol)) {
        padding-left: 1.5em;
    }
    .doc :global(ul) {
        list-style: disc;
    }
    .doc :global(ol) {
        list-style: decimal;
    }
    .doc :global(li) {
        margin: 0.35em 0;
        padding-left: 0.2em;
    }
    .doc :global(li::marker) {
        color: var(--rw-primary);
        font-family: var(--rw-font-mono);
        font-size: 0.9em;
    }
    .doc :global(:is(li > ul, li > ol)) {
        margin: 0.3em 0;
    }
    .doc :global(strong) {
        font-weight: 650;
        color: var(--rw-on-surface);
    }
    .doc :global(a) {
        color: var(--rw-primary-hover);
        text-decoration: underline;
        text-decoration-color: var(--rw-primary-soft-border);
        text-decoration-thickness: 1px;
        text-underline-offset: 3px;
    }
    .doc :global(a:hover) {
        text-decoration-color: currentColor;
    }
    .doc :global(:not(pre) > code) {
        font-family: var(--rw-font-mono);
        font-size: 0.85em;
        padding: 0.1em 0.38em;
        border-radius: 3px;
        background: var(--rw-primary-soft);
        color: var(--rw-primary-active);
        overflow-wrap: break-word;
    }
    :global(:root.dark) .doc :global(:not(pre) > code) {
        color: var(--rw-primary);
    }
    .doc :global(pre) {
        margin: 1.4em 0;
        padding: 16px 18px;
        overflow-x: auto;
        border: 1px solid var(--rw-term-line);
        border-radius: 3px;
        background: var(--rw-term);
        color: var(--rw-term-text);
        font-family: var(--rw-font-mono);
        font-size: 13.5px;
        line-height: 1.6;
    }
    .doc :global(pre code) {
        font: inherit;
        color: inherit;
        background: none;
        padding: 0;
    }
    .doc :global(blockquote) {
        margin: 1.4em 0;
        padding: 0.6em 1em;
        /* A note card, not a keyline: no coloured stripe down its edge. */
        border: 1px solid var(--rw-outline-faint);
        border-radius: 3px;
        background: var(--rw-surface-sunken);
        color: var(--rw-on-surface);
    }
    .doc :global(blockquote > :first-child) {
        margin-top: 0;
    }
    .doc :global(blockquote > :last-child) {
        margin-bottom: 0;
    }
    .doc :global(table) {
        display: block;
        max-width: 100%;
        margin: 1.4em 0;
        overflow-x: auto;
        border-collapse: collapse;
        font-size: 14.5px;
        line-height: 1.5;
    }
    .doc :global(:is(th, td)) {
        padding: 9px 14px;
        border: 1px solid var(--rw-outline);
        text-align: left;
        vertical-align: top;
    }
    .doc :global(th) {
        background: var(--rw-surface);
        font-family: var(--rw-font-mono);
        font-size: 12px;
        font-weight: 600;
        letter-spacing: 0.04em;
        text-transform: uppercase;
        color: var(--rw-on-surface-muted);
        white-space: nowrap;
    }
    .doc :global(td:first-child:has(> code:only-child)) {
        white-space: nowrap;
    }
    .doc :global(thead:not(:has(th:not(:empty)))) {
        display: none;
    }
    .doc :global(hr) {
        margin: 2.5em 0;
        border: 0;
        border-top: 1px solid var(--rw-outline);
    }
    .doc :global(.shot) {
        display: block;
        margin: 1.4em 0;
    }
    .doc :global(img) {
        display: block;
        max-width: 100%;
        border: 1px solid var(--rw-outline);
        border-radius: 3px;
    }
    /* Diagrams from docs/images/, inlined. Their own styles follow the OS
       theme (for GitHub); here they follow the dashboard's. */
    .doc :global(.diagram) {
        display: block;
        margin: 1.6em 0;
    }
    .doc :global(.diagram svg) {
        display: block;
        width: 100%;
        height: auto;
        font-family: var(--rw-font-mono);
    }
    .doc :global(.diagram .rwd-box) {
        fill: var(--rw-surface-raised);
        stroke: var(--rw-outline-hover);
    }
    .doc :global(.diagram .rwd-sta) {
        fill: var(--rw-primary-soft);
        stroke: var(--rw-primary);
    }
    .doc :global(.diagram .rwd-chip) {
        fill: var(--rw-surface-raised);
        stroke: var(--rw-primary-soft-border);
    }
    .doc :global(.diagram .rwd-bus) {
        fill: var(--rw-primary-soft);
        stroke: var(--rw-primary-soft-border);
    }
    .doc :global(.diagram .rwd-dash) {
        stroke: var(--rw-primary-soft-border);
    }
    .doc :global(.diagram .rwd-line) {
        stroke: var(--rw-on-surface-faint);
    }
    .doc :global(.diagram .rwd-head) {
        fill: var(--rw-on-surface-faint);
    }
    .doc :global(.diagram .rwd-t) {
        fill: var(--rw-on-surface);
    }
    .doc :global(.diagram .rwd-s) {
        fill: var(--rw-on-surface-muted);
    }
    .doc :global(.diagram .rwd-a) {
        fill: var(--rw-primary);
    }
    .doc > :global(:first-child) {
        margin-top: 0;
    }
</style>
