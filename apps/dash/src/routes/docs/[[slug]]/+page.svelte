<!--
  The built-in docs. Public: signed out it renders on its own with a sign-in
  link; signed in, the root layout wraps it in the app shell.
-->
<script lang="ts">
    import { page } from "$app/state";
    import { tick } from "svelte";
    import { LinkButton, Logo } from "@runwisp/ui";
    import { docPages, docSections, docToc, renderDoc } from "#lib/docs.js";
    import type { PageData } from "./$types";

    let { data }: { data: PageData } = $props();

    const html = $derived(data.doc.plain ? "" : renderDoc(data.doc));
    const toc = $derived(docToc(data.doc));
    const section = $derived(docSections.find((s) => s.pages.includes(data.doc))?.title);
    const index = $derived(docPages.indexOf(data.doc));
    const prev = $derived(docPages[index - 1]);
    const next = $derived(docPages[index + 1]);
    const signedOut = $derived(!page.data.user?.activeOrgId);

    // Deep links (#first-boot) land before the page renders the markdown, and
    // before the web fonts: their swap reflows the text above the heading and
    // pushes it out of view, so scroll again once they're in. (The first scroll
    // lays the page out, which is what starts the font loads fonts.ready waits on.)
    $effect(() => {
        void html;
        const id = decodeURIComponent(page.url.hash.slice(1));
        const scroll = () => document.getElementById(id)?.scrollIntoView();
        if (id)
            tick()
                .then(scroll)
                .then(() => document.fonts.ready)
                .then(scroll);
    });
</script>

<svelte:head>
    <title>{data.doc.title} · RunWisp Station docs</title>
</svelte:head>

{#if signedOut}
    <header
        class="sticky top-0 z-10 flex items-center justify-between border-b border-outline bg-surface-raised/90 px-6 py-3 backdrop-blur"
    >
        <a href="/docs" class="flex items-center gap-2 font-mono font-bold text-on-surface">
            <Logo size="md" /> Station docs
        </a>
        <LinkButton variant="secondary" size="sm" href="/login">Sign in</LinkButton>
    </header>
{/if}

<div class="mx-auto flex max-w-7xl flex-col gap-6 p-4 sm:p-6 lg:flex-row lg:gap-8">
    <nav
        class="flex shrink-0 flex-col gap-5 lg:sticky lg:top-6 lg:max-h-[calc(100vh-3rem)] lg:w-56 lg:self-start lg:overflow-y-auto lg:py-2"
        aria-label="Docs"
    >
        {#each docSections as s (s.title)}
            <div>
                <p class="eyebrow px-3 pb-2">{s.title}</p>
                <ul class="flex flex-wrap gap-1 lg:flex-col lg:gap-0">
                    {#each s.pages as p (p.slug)}
                        {@const active = p.slug === data.doc.slug}
                        <li>
                            <a
                                href="/docs/{p.slug}"
                                aria-current={active ? "page" : undefined}
                                class="block rounded-[3px] px-3 py-1.5 text-sm lg:rounded-l-none lg:border-l-2 {active
                                    ? 'border-primary bg-primary-soft font-medium text-on-surface'
                                    : 'border-outline text-on-surface-muted hover:border-outline-hover hover:bg-surface-sunken hover:text-on-surface'}"
                                >{p.title}</a
                            >
                        </li>
                    {/each}
                </ul>
            </div>
        {/each}
        {#if signedOut}
            <a
                href="/api-docs/"
                class="mx-3 flex items-center justify-between rounded-[3px] border border-outline bg-surface-raised px-3 py-2 font-mono text-xs text-on-surface-muted shadow-xs hover:border-primary hover:text-primary"
                >API reference <span aria-hidden="true">↗</span></a
            >
        {/if}
    </nav>

    <main class="flex min-w-0 flex-1 gap-8">
        <article
            class="min-w-0 flex-1 rounded-[3px] border border-outline bg-surface-raised px-5 py-8 shadow-sm sm:px-10 sm:py-10 lg:px-14"
        >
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
                            <span class="font-mono font-semibold text-on-surface">{prev.title}</span
                            >
                        </a>
                    {:else}<span></span>{/if}
                    {#if next}
                        <a href="/docs/{next.slug}" class="pager sm:text-right">
                            <span class="eyebrow text-on-surface-faint">Next →</span>
                            <span class="font-mono font-semibold text-on-surface">{next.title}</span
                            >
                        </a>
                    {/if}
                </div>
            {/if}
        </article>

        {#if toc.length > 1}
            <aside
                class="hidden w-52 shrink-0 self-start xl:sticky xl:top-6 xl:block xl:py-2"
                aria-label="On this page"
            >
                <p class="eyebrow pb-2">On this page</p>
                <ul class="flex flex-col border-l border-outline text-sm">
                    {#each toc as h (h.id)}
                        <li>
                            <a
                                href="#{h.id}"
                                class="-ml-px block border-l border-transparent py-1 pl-3 text-on-surface-muted hover:border-primary hover:text-on-surface"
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
        transition: border-color 0.15s;
    }
    .pager:hover {
        border-color: var(--rw-primary);
    }
    aside :global(code) {
        font-family: var(--rw-font-mono);
        font-size: 0.9em;
    }

