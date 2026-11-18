<script lang="ts">
    import { apiClient } from "#lib/api/client.js";
    import type { components } from "#lib/api/schema.js";
    import { errorMessage, unwrap } from "#lib/api/errors.js";
    import { loadInstanceOrgs, loadInstanceUsers } from "#lib/api/instance.js";
    import { untrack } from "svelte";
    import { gotoForbidden } from "#lib/auth/permissions.js";
    import PagedList from "./PagedList.svelte";
    import {
        Alert,
        Card,
        ErrorState,
        Link,
        PageContainer,
        PageHeader,
        type Column,
    } from "@runwisp/ui";
    import { formatCalendarDate, formatDateTime } from "@runwisp/ui/utils/format.js";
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
        if (!operator) gotoForbidden();
    });

    const SIGNUP: Record<string, string> = {
        open: "Open: anyone can sign up",
        "invite-only": "Invite only",
        disabled: "Disabled",
    };
    const yesNo = (v: boolean) => (v ? "Yes" : "No");
    const date = (iso?: string) => (iso ? formatCalendarDate(iso) : "—");

    let settings = $derived(
        instance
            ? [
                  ["Sign-up", SIGNUP[instance.signupMode] ?? instance.signupMode],
                  ["Email (SMTP)", instance.emailEnabled ? "Configured" : "Not configured"],
                  [
                      "Single sign-on",
                      !instance.oidcEnabled
                          ? "Off"
                          : instance.oidcNeedsLicense
                            ? "Paused: this provider needs a license key"
                            : instance.oidcOnly
                              ? "On, password sign-in off"
                              : "On",
                  ],
                  ["Update check", instance.updateCheckEnabled ? "On" : "Off"],
              ]
            : [],
    );

    // The station pages these in one order each: orgs by name, users by
    // sign-up time.
    const orgColumns: Column<Org>[] = [
        { key: "name", label: "Name" },
        { key: "createdAt", label: "Created", render: orgCreatedCell },
        { key: "members", label: "Members", align: "right" },
        { key: "runners", label: "Runners", align: "right" },
    ];
    const userColumns: Column<User>[] = [
        { key: "email", label: "Email" },
        { key: "name", label: "Name" },
        { key: "createdAt", label: "Created", render: userCreatedCell },
        { key: "lastActiveAt", label: "Last active", render: lastActiveCell },
        { key: "verified", label: "Verified", render: verifiedCell },
    ];
</script>

{#snippet orgCreatedCell(o: Org)}
    <span class="text-sm text-on-surface-muted">{date(o.createdAt)}</span>
{/snippet}

{#snippet userCreatedCell(u: User)}
    <span class="text-sm text-on-surface-muted">{date(u.createdAt)}</span>
{/snippet}

{#snippet lastActiveCell(u: User)}
    <span class="text-sm text-on-surface-muted">
        {u.lastActiveAt ? formatDateTime(u.lastActiveAt) : "—"}
    </span>
{/snippet}

{#snippet verifiedCell(u: User)}
    <span class="text-sm text-on-surface-muted">{yesNo(u.verified)}</span>
{/snippet}

{#snippet facts(rows: string[][])}
    <dl class="grid grid-cols-[max-content_1fr] gap-x-6 gap-y-2 text-sm">
        {#each rows as [label, value] (label)}
            <dt class="text-on-surface-muted">{label}</dt>
            <dd class="text-on-surface">{value}</dd>
        {/each}
    </dl>
{/snippet}

<PageContainer class="space-y-6">
    <PageHeader
        title="Station"
        subtitle="This installation's settings, license and accounts. Settings change through environment variables."
    />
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
        <div class="grid gap-6 md:grid-cols-2">
            <Card padding="lg">
                <h2 class="mb-4 text-lg font-semibold text-on-surface">Settings</h2>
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
            columns={orgColumns}
            placeholder="Search name or id"
            initial={data.orgs}
            load={loadInstanceOrgs}
        />
        <PagedList
            title="Users"
            columns={userColumns}
            placeholder="Search email or name"
            initial={data.users}
            load={loadInstanceUsers}
        />
    {/if}
</PageContainer>
