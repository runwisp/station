<script lang="ts">
    import { PageTitle } from "@runwisp/station-ui";
    import { apiClient } from "#lib/api/client.js";
    import type { components } from "#lib/api/schema.js";
    import { errorMessage, unwrap } from "#lib/api/errors.js";
    import { loadInstanceOrgs, loadInstanceUsers } from "#lib/api/instance.js";
    import { untrack } from "svelte";
    import { MediaQuery } from "svelte/reactivity";
    import { goto } from "$app/navigation";
    import PagedList from "./PagedList.svelte";
    import { Alert, Badge, Card, ErrorState, Link, PageContainer, type Column } from "@runwisp/ui";
    import {
        formatCalendarDate,
        formatDateTime,
        formatRelativeCompact,
    } from "@runwisp/ui/utils/format.js";
    import type { PageData } from "./$types";
    import LicenseCard from "./LicenseCard.svelte";

    type Instance = components["schemas"]["InstanceOutputBody"];
    type Org = components["schemas"]["InstanceOrgDTO"];
    type User = components["schemas"]["InstanceUserDTO"];

    let { data }: { data: PageData } = $props();
    let operator = $derived(!!data.user?.instance.operator);

    let instance = $state<Instance | null>(null);
    let loadError = $state<string | null>(null);
    // Adopt the load before the page renders; the license card edits it.
    $effect.pre(() => {
        const { instance: loaded, loadError: error } = data;
        untrack(() => {
            instance = loaded;
            loadError = error;
        });
    });

    function load() {
        loadError = null;
        apiClient
            .GET("/api/v1/instance")
            .then((res) => (instance = unwrap(res)))
            .catch((err) => (loadError = errorMessage(err, "The overview couldn't be loaded.")));
    }

    $effect(() => {
        if (!operator) goto("/forbidden?reason=operator", { replace: true });
    });

    const SIGNUP: Record<string, string> = {
        open: "Open: anyone can sign up",
        "invite-only": "Invite only",
        disabled: "Disabled",
    };
    const date = (iso?: string) => (iso ? formatCalendarDate(iso) : "—");

    // Each setting changes through environment variables; href is the docs
    // section that says which.
    type Setting = { label: string; value: string; href: string; note?: string };
    let settings = $derived<Setting[]>(
        instance
            ? [
                  {
                      label: "Sign-up",
                      value: SIGNUP[instance.signupMode] ?? instance.signupMode,
                      href: "/docs/sign-in#who-can-sign-up",
                  },
                  {
                      label: "Email (SMTP)",
                      value: instance.emailEnabled ? "Configured" : "Not configured",
                      href: "/docs/sign-in#email",
                      note: instance.emailEnabled
                          ? undefined
                          : "Nothing is mailed: no emailed invites, password resets or email notifications.",
                  },
                  {
                      label: "Single sign-on",
                      value: !instance.oidcEnabled
                          ? "Off"
                          : instance.oidcNeedsLicense
                            ? "Paused: this provider needs a license key"
                            : instance.oidcOnly
                              ? "On, password sign-in off"
                              : "On",
                      href: "/docs/sign-in#single-sign-on-openid-connect",
                  },
                  {
                      label: "Update check",
                      value: instance.updateCheckEnabled ? "On" : "Off",
                      href: "/docs/monitoring#update-check",
                  },
              ]
            : [],
    );

    // A phone drops Created, so names have room to read.
    const wide = new MediaQuery("min-width: 640px");
    const fit = <T,>(c: Column<T>[]) => (wide.current ? c : c.filter((x) => x.key !== "createdAt"));

    // The station pages these in one order each: orgs by name, users by
    // sign-up time.
    const orgColumns: Column<Org>[] = [
        { key: "name", label: "Name", width: "100%", render: orgNameCell },
        { key: "createdAt", label: "Created", render: orgCreatedCell },
        { key: "members", label: "Members", align: "right" },
        { key: "runners", label: "Runners", align: "right" },
    ];
    const userColumns: Column<User>[] = [
        { key: "email", label: "User", width: "100%", render: userCell },
        { key: "createdAt", label: "Created", render: userCreatedCell },
        { key: "lastActiveAt", label: "Last active", render: lastActiveCell },
    ];
</script>

<!-- w-0 min-w-full: the name takes the room left over and truncates,
     instead of wrapping a long one over three lines. -->
{#snippet orgNameCell(o: Org)}
    <span class="block w-0 min-w-full truncate text-sm text-on-surface" title={o.name}
        >{o.name}</span
    >
{/snippet}

{#snippet orgCreatedCell(o: Org)}
    <span class="text-sm whitespace-nowrap text-on-surface-muted">{date(o.createdAt)}</span>
{/snippet}

{#snippet userCreatedCell(u: User)}
    <span class="text-sm whitespace-nowrap text-on-surface-muted">{date(u.createdAt)}</span>
{/snippet}

{#snippet lastActiveCell(u: User)}
    <span
        class="text-sm whitespace-nowrap text-on-surface-muted"
        title={u.lastActiveAt ? formatDateTime(u.lastActiveAt) : undefined}
    >
        {u.lastActiveAt ? `${formatRelativeCompact(u.lastActiveAt)} ago` : "—"}
    </span>
{/snippet}

<!-- Name over email, as on the members list. Most accounts are verified;
     only the exception is marked. -->
{#snippet userCell(u: User)}
    <div class="w-0 min-w-full text-sm">
        <div class="flex items-center gap-2">
            <span class="truncate font-medium text-on-surface">{u.name || u.email}</span>
            {#if !u.verified}
                <Badge variant="warning" size="sm" class="shrink-0">Unverified</Badge>
            {/if}
        </div>
        {#if u.name}
            <div class="truncate text-xs text-on-surface-muted" title={u.email}>{u.email}</div>
        {/if}
    </div>
{/snippet}

{#snippet facts(rows: Setting[])}
    <dl class="grid grid-cols-[max-content_1fr_auto] gap-x-6 gap-y-2 text-sm">
        {#each rows as row (row.label)}
            <dt class="text-on-surface-muted">{row.label}</dt>
            <dd class="text-on-surface">
                {row.value}
                {#if row.note}
                    <span class="block text-xs text-on-surface-muted">{row.note}</span>
                {/if}
            </dd>
            <dd><Link href={row.href} variant="muted" class="text-xs">How to change</Link></dd>
        {/each}
    </dl>
{/snippet}

<PageContainer class="space-y-5">
    <PageTitle title="Station" />
    {#if loadError}
        <ErrorState title="Couldn't load the overview" message={loadError} onRetry={load} />
    {:else if instance}
        {#if instance.oidcNeedsLicense}
            <Alert variant="warning" title="Single sign-on is paused">
                This station signs in through an enterprise identity provider (Microsoft Entra ID,
                ADFS, Okta, Ping and the like), which needs a license key. Until one is set, nobody
                can sign in through it; people already signed in stay signed in, and you, as the
                station's operator, can sign in with a password. Nothing is deleted. Set a key below
                and single sign-on comes back.
                <Link href="https://runwisp.com/licensing" external>About licensing</Link>
            </Alert>
        {/if}
        <div class="grid gap-6 xl:grid-cols-2">
            <Card padding="lg">
                <h2 class="mb-4 text-sm font-semibold text-on-surface">Settings</h2>
                {@render facts(settings)}
            </Card>
            <LicenseCard
                bind:license={instance.license}
                email={data.user?.email ?? ""}
                name={data.user?.name ?? ""}
            />
        </div>
        <PagedList
            title="Organizations"
            columns={fit(orgColumns)}
            placeholder="Search name or id"
            initial={data.orgs}
            load={loadInstanceOrgs}
        />
        <PagedList
            title="Users"
            columns={fit(userColumns)}
            placeholder="Search email or name"
            initial={data.users}
            load={loadInstanceUsers}
        />
    {/if}
</PageContainer>
