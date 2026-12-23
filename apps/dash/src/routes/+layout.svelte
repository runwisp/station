<script lang="ts">
    import { pageTitle as detailTitle } from "#lib/page-title.svelte.js";
    import "./layout.css";
    import { afterNavigate, beforeNavigate, goto, refreshAll } from "$app/navigation";
    import { navigating, page } from "$app/state";
    import { hadSession, logout, setActiveOrg, storeSignedIn } from "#lib/auth/session.js";
    import { ApiError, toastError } from "#lib/api/errors.js";
    import { can } from "#lib/auth/permissions.js";
    import { resolve } from "$app/paths";
    import { ErrorState, ToastContainer } from "@runwisp/ui";
    import { pageTrail, rememberPageUrl } from "@runwisp/station-ui";
    import { makeNavigation, sectionTitle } from "#lib/navigation.js";
    import { searchScopeFor } from "#lib/top-search.svelte.js";
    import AppHeader from "#lib/components/AppHeader.svelte";
    import AppSidebar from "#lib/components/AppSidebar.svelte";
    import LicenseBanner from "#lib/components/LicenseBanner.svelte";
    import ProxyBanner from "#lib/components/ProxyBanner.svelte";
    import { inbox } from "#lib/notifications/inbox.svelte.js";
    import type { LayoutData } from "./$types";

    import { untrack, type Snippet } from "svelte";
    let { children, data }: { children: Snippet; data: LayoutData } = $props();
    type DashboardUser = NonNullable<LayoutData["user"]>;

    let user = $derived(data.user);

    let sidebarOpen = $state(false);
    // Height of the header floating over the page scroller, which pads its
    // top by it so the page starts below the header and scrolls up under it.
    let chromeHeight = $state(0);
    let busy = $state(false);
    let loginRedirecting = $state(false);
    let selectedOrgId = $state<string>("");

    let activeOrgName = $derived(user?.activeOrgName);

    // The top bar search starts scoped to the task or runner whose pages these
    // are; the chip's ✕ widens it to the org until the next page.
    let scopeCleared = $state(false);
    let searchScope = $derived(
        scopeCleared || detailTitle.failed
            ? null
            : searchScopeFor(page.url.pathname, pageTrail.items),
    );

    let isAuthRoute = $derived(
        page.url.pathname === "/login" ||
            page.url.pathname === "/signup" ||
            page.url.pathname.startsWith("/signup/success") ||
            page.url.pathname === "/forgot-password" ||
            page.url.pathname === "/reset-password" ||
            page.url.pathname.startsWith("/verify-email") ||
            page.url.pathname.startsWith("/invite"),
    );
    let isOnboardingRoute = $derived(page.url.pathname.startsWith("/onboarding"));
    // Readable signed out too; signed in they render inside the shell.
    let isPublicRoute = $derived(page.url.pathname.startsWith("/docs"));
    let showShell = $derived(!!(user && user.activeOrgId && !isAuthRoute && !isOnboardingRoute));

    function ensureAuthenticatedUser(
        currentUser: LayoutData["user"],
    ): currentUser is DashboardUser {
        if (currentUser) {
            return true;
        }

        if (loginRedirecting) {
            return false;
        }

        loginRedirecting = true;
        // Remember where the user was headed so login can send them back, and
        // tell it when a session we held has ended (expired or revoked).
        const next = page.url.pathname + page.url.search;
        const query = [
            next !== "/" ? `next=${encodeURIComponent(next)}` : "",
            hadSession() ? "reason=session-ended" : "",
        ]
            .filter(Boolean)
            .join("&");
        storeSignedIn(false);
        goto(query ? `${resolve("login")}?${query}` : resolve("login"));
        return false;
    }

    function redirectToOnboardingUnlessThere(isOnboarding: boolean) {
        if (!isOnboarding) {
            goto(resolve("onboarding"));
        }
    }

    function applySelectedOrg(currentUser: DashboardUser) {
        const activeOrgId = currentUser.activeOrgId;
        if (selectedOrgId || typeof activeOrgId !== "string") {
            return;
        }

        selectedOrgId = activeOrgId;
    }

    $effect(() => {
        if (isAuthRoute || data.unreachable) return;
        if (isPublicRoute && !user?.activeOrgId) return;

        if (!ensureAuthenticatedUser(user)) {
            return;
        }
        storeSignedIn(true);

        // /me names an active org only while the user still belongs to it.
        if (!user.activeOrgId) {
            redirectToOnboardingUnlessThere(isOnboardingRoute);
            return;
        }

        // ?create is the org menu's "Create organization"; stay for it.
        if (isOnboardingRoute && !page.url.searchParams.has("create")) {
            goto(resolve("/"));
            return;
        }

        applySelectedOrg(user);
    });

    // A deep link from outside (a notification's "View run") names its org in
    // ?org=, since pages show the active org: switch to it, then reload the
    // same page without the param. Already active, or not a member (the switch is
    // refused): just drop it.
    // Only run pages honour it (the one link that carries it), so a crafted
    // link can't switch the org under a page that writes, like /notifiers/new.
    $effect(() => {
        if (!user?.activeOrgId) return;
        const org = page.url.searchParams.get("org");
        if (!org) return;
        const url = new URL(page.url.href);
        url.searchParams.delete("org");
        const runPage = /^\/tasks\/[^/]+\/runs\/[^/]+\/?$/.test(url.pathname);
        const drop = () => goto(url.pathname + url.search + url.hash, { replace: true });
        if (!runPage || org === user.activeOrgId) {
            drop();
            return;
        }
        busy = true;
        setActiveOrg(org)
            .then(() => window.location.replace(url.href))
            .catch((err: unknown) => {
                busy = false;
                if (err instanceof ApiError && (err.status === 403 || err.status === 410)) drop();
                else toastError(err, "Couldn't switch organization.");
            });
    });

    // Switch Org
    $effect(() => {
        if (!user?.activeOrgId) return;
        if (!selectedOrgId) return;
        if (selectedOrgId === user.activeOrgId) return;

        const previousOrgId = user.activeOrgId;
        busy = true;

        setActiveOrg(selectedOrgId)
            .then(() => {
                // Detail pages (/tasks/<id>) belong to the old org, so land on
                // the section's list page instead of a "not found".
                const section = page.url.pathname.split("/")[1];
                window.location.href = section ? `/${section}` : "/";
            })
            .catch((err: unknown) => {
                toastError(err, "Couldn't switch organization.");
                // Snap the picker back so it reflects the org still in effect.
                selectedOrgId = previousOrgId;
                busy = false;
            });
    });

    async function handleSignOut() {
        busy = true;
        try {
            await logout();
            window.location.href = "/";
        } catch (err) {
            toastError(err, "Couldn't sign out.");
            busy = false;
        }
    }

    let navigation = $derived(
        makeNavigation(page.url, user?.permissions ?? [], !!user?.instance.operator),
    );
    let title = $derived(sectionTitle(page.url.pathname, navigation));
    // Only when the path changes: a query-only navigation (a filter, a tab)
    // keeps the same page, whose title effect wouldn't re-run.
    beforeNavigate(({ from, to }) => {
        if (from?.url.pathname !== to?.url.pathname) detailTitle.detail = "";
    });

    // <main> is the scroll container, not the window, so SvelteKit's own scroll
    // handling never touches it: without this a new page opens at the previous
    // page's offset. Back/forward restores the offset the page was left at.
    // ponytail: keyed by URL, so two history entries of the same URL share one
    // offset; key by history index if that ever matters.
    let mainEl: HTMLElement | undefined = $state();
    // The header spans the scroller's scrollbar, so the page's right inset
    // counts the bar: content then ends 24px in from the header's edge with
    // classic (8px) and overlay (0px) scrollbars alike.
    let mainScrollbar = $state(0);
    $effect(() => {
        const el = mainEl;
        if (!el) return;
        const ro = new ResizeObserver(() => (mainScrollbar = el.offsetWidth - el.clientWidth));
        ro.observe(el);
        return () => ro.disconnect();
    });
    // eslint-disable-next-line svelte/prefer-svelte-reactivity -- read only in callbacks, never rendered
    const scrollByUrl = new Map<string, number>();
    beforeNavigate(({ from }) => {
        if (mainEl && from) scrollByUrl.set(from.url.href, mainEl.scrollTop);
    });
    afterNavigate(({ type, to }) => {
        // Breadcrumbs lead back to a page as it was left (see rememberPageUrl).
        if (to) rememberPageUrl(to.url);
        const el = mainEl;
        if (!el || type === "enter" || to?.url.hash) return;
        const target = type === "popstate" ? (scrollByUrl.get(to?.url.href ?? "") ?? 0) : 0;
        el.scrollTop = target;
        // Pages fetch their data after mounting, so the saved offset may not
        // exist yet: keep re-applying it as content grows, for up to 2s, unless
        // the user starts scrolling first.
        if (el.scrollTop >= target - 1) return;
        const start = performance.now();
        let userScrolled = false;
        const stop = () => (userScrolled = true);
        const events = ["wheel", "touchstart", "keydown", "pointerdown"] as const;
        events.forEach((e) => el.addEventListener(e, stop, { once: true, passive: true }));
        const retry = () => {
            if (!userScrolled) el.scrollTop = target;
            if (!userScrolled && el.scrollTop < target - 1 && performance.now() - start < 2000)
                requestAnimationFrame(retry);
            else events.forEach((e) => el.removeEventListener(e, stop));
        };
        requestAnimationFrame(retry);
    });

    // Pages read their URL query untracked, since their own filter and tab
    // write-backs (replace gotos) mustn't reload them. A link or back/forward
    // to the same page with another query (the sidebar's Runs from a filtered
    // /runs) is a fresh visit, though: rerun the loads and remount the page
    // with the new data, in the same update, so the old instance never sees
    // it (it would write its own filter back into the URL).
    let visit = $state(0);
    let freshVisit = false;
    afterNavigate(({ type, from, to }) => {
        if (
            (type === "link" || type === "popstate") &&
            from?.route.id === to?.route.id &&
            from?.url.pathname === to?.url.pathname &&
            from?.url.search !== to?.url.search
        ) {
            freshVisit = true;
            void refreshAll();
        }
    });
    $effect.pre(() => {
        void page.data;
        if (!freshVisit) return;
        freshVisit = false;
        untrack(() => visit++);
    });

    // Close the mobile drawer on navigation.
    let lastPath = page.url.pathname;
    $effect(() => {
        const path = page.url.pathname;
        if (path !== lastPath) {
            lastPath = path;
            sidebarOpen = false;
            scopeCleared = false;
        }
    });

    let canSeeNotifications = $derived(can(user?.permissions ?? [], "notifications.read"));

    // Keep the in-app inbox store (bell badge + dropdown) bound to the active
    // org and live over SSE. Gated on the read permission so a member without
    // it never opens a stream the server would 403.
    $effect(() => {
        if (showShell && user?.activeOrgId && canSeeNotifications) {
            inbox.start(user.activeOrgId);
        } else {
            inbox.stop();
        }
        return () => inbox.stop();
    });
</script>

<svelte:head>
    <!-- Icons live in app.html; +error.svelte sets its own title. -->
    {#if !page.error}
        <!-- The org name only inside the shell: a signed-out sign-in page
             mustn't show the last org this browser used. -->
        <title
            >{[
                detailTitle.failed || detailTitle.detail || title,
                // Profile is the user's, not the org's.
                showShell && page.url.pathname !== "/profile" ? activeOrgName : "",
                "RunWisp Station",
            ]
                .filter(Boolean)
                .join(" · ")}</title
        >
    {/if}
</svelte:head>

{#if data.unreachable && !isAuthRoute && !isPublicRoute}
    <div class="flex min-h-screen items-center justify-center bg-surface-sunken p-6">
        <ErrorState
            variant="disconnected"
            title="Can't reach the station"
            message="The station server isn't responding. Check that it's running, then retry."
            onRetry={() => window.location.reload()}
            class="w-full max-w-md"
        />
    </div>
{:else if showShell}
    <!-- `isolate`: every card's lift (theme.css `lift`) is cast into this
         root's bottom layer, under every card in the shell. -->
    <div
        class="isolate flex h-screen w-full overflow-hidden bg-surface-sunken font-sans text-on-surface antialiased selection:bg-primary-soft selection:text-primary-soft-text"
    >
        <AppSidebar user={user!} {navigation} bind:open={sidebarOpen} bind:selectedOrgId />

        <!-- The page is cards on the page tone. The header floats over the
             page scroller (DESIGN.md "App shell"): the scroller runs the full
             height and pads its top by the header's height, so the page
             scrolls up under the frosted glass. Nothing here clips a card's
             lift: the scroller runs to the window edge on the right and 2rem
             under the sidebar on the left (the sidebar's nav is above it), so
             a card flush with the sidebar still casts to its left. -->
        <div class="grid min-w-0 flex-1 grid-cols-1 grid-rows-[auto_minmax(0,1fr)] md:-ml-8">
            <!-- Under the page scroller, where the header sits: an opaque card
                 backing, so the header glass reads as a plain card until the
                 page scrolls under it. It casts the header's lift, which the
                 header can't (its z-index wrapper would trap it). -->
            <div
                aria-hidden="true"
                class="relative col-start-1 row-start-1 hidden self-start rounded-[3px] bg-surface-raised md:lift md:mt-2 md:mr-2 md:ml-8 md:block"
                style:height="{Math.max(52, chromeHeight - 8)}px"
            ></div>
            <!-- self-start: stretched to the row, it would keep the backing's
                 height after a page's strip goes away, and never shrink.
                 The strip above the card is the page tone, or the page would
                 show through it as it scrolls by. -->
            <div
                bind:clientHeight={chromeHeight}
                class="relative z-20 col-start-1 row-start-1 self-start md:mr-2 md:ml-8 md:pt-2 md:before:absolute md:before:inset-x-0 md:before:top-0 md:before:h-2 md:before:bg-surface-sunken"
            >
                <AppHeader
                    user={user!}
                    {busy}
                    {searchScope}
                    {canSeeNotifications}
                    onClearScope={() => (scopeCleared = true)}
                    onMenuToggle={() => (sidebarOpen = !sidebarOpen)}
                    onSignOut={handleSignOut}
                />
            </div>

            <!-- stable gutter: content mustn't shift sideways when a page starts or
                 stops needing a scrollbar. A full-bleed page (.page-fill) opts out,
                 or the gutter shows as a strip beside it.
                 relative: an sr-only input (a radio card) is absolute, and would
                 otherwise stretch the window past the shell's height. -->
            <main
                bind:this={mainEl}
                aria-busy={!!navigating.to &&
                    navigating.to.url.pathname !== navigating.from?.url.pathname}
                class="relative col-start-1 row-span-2 row-start-1 [scrollbar-gutter:stable] overflow-y-auto has-[.page-fill]:[scrollbar-gutter:auto] md:pr-[max(0px,8px-var(--rw-sb,0px))] md:pl-8"
                style:padding-top="{chromeHeight}px"
                style:scroll-padding-top="{chromeHeight}px"
                style:--rw-chrome-h="{chromeHeight}px"
                style:--rw-sb="{mainScrollbar}px"
            >
                {#if can(user?.permissions ?? [], "org.manage.settings")}
                    <LicenseBanner latestVersion={user?.instance.latestVersion} />
                {/if}
                {#if user?.instance.untrustedProxy}
                    <ProxyBanner proxy={user.instance.untrustedProxy} />
                {/if}
                {#key visit}
                    {@render children()}
                {/key}
            </main>
        </div>
    </div>
{:else}
    {@render children()}
{/if}

<!-- Shown while the next page loads; its delay keeps a quick (preloaded)
     navigation from flashing it. -->
{#if navigating.to}
    <div class="nav-progress" role="progressbar" aria-label="Loading page"></div>
{/if}

<ToastContainer />
