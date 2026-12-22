<script lang="ts">
    import { goto } from "$app/navigation";
    import { page } from "$app/state";
    import { CirclePause, CirclePlay, Plus } from "@lucide/svelte";
    import { EmptyState, ErrorState, PageContainer, TickingNow } from "@runwisp/ui";
    import { EntityDetailHeader, PageTabs } from "@runwisp/station-ui";
    import { apiClient } from "#lib/api/client.js";
    import { ApiError, errorMessage, toastError, unwrap } from "#lib/api/errors.js";
    import { can } from "#lib/auth/permissions.js";
    import { liveRefresh } from "#lib/live-refresh.js";
    import { pageTitle } from "#lib/page-title.svelte.js";
    import RequireOrg from "#lib/components/RequireOrg.svelte";
    import { deleteCheckIn, patchCheckIn } from "#lib/checkins/api.js";
    import { STATES, statusLabel, TONE_TEXT, type CheckInDetail } from "#lib/checkins/checkins.js";
    import { scheduleText } from "#lib/checkins/schedule.js";
    import CheckInPings from "#lib/checkins/CheckInPings.svelte";
    import CheckInSettings from "#lib/checkins/CheckInSettings.svelte";
    import FirstPing from "#lib/checkins/FirstPing.svelte";
    import type { PageData } from "./$types";

    let { data }: { data: PageData } = $props();
    let user = $derived(data.user);
    let orgId = $derived(user?.activeOrgId ?? "");
    let perms = $derived(user?.permissions ?? []);
    let canEdit = $derived(can(perms, "checkins.manage.edit"));
    let canDelete = $derived(can(perms, "checkins.manage.delete"));
    let name = $derived(page.params.name ?? "");

    // The open tab and the picked machine live in the URL, so a reload or a
    // shared link shows the same page.
    let tab = $derived(page.url.searchParams.get("tab") === "settings" ? "settings" : "pings");
    let machine = $derived(page.url.searchParams.get("machine") ?? "");
    function setParam(key: string, value: string) {
        const url = new URL(page.url.href);
        if (value) url.searchParams.set(key, value);
        else url.searchParams.delete(key);
        return goto(url.pathname + url.search, { replace: true, reset: false });
    }

    let checkIn = $state.raw<CheckInDetail | null>(null);
    let loadError = $state<string | null>(null);
    let missing = $state(false);

    $effect(() => {
        pageTitle.detail = name;
    });

    // Only the newest load lands, so a slow refresh can't undo a change.
    let seq = 0;
    async function load(background = false) {
        if (!orgId || !name) return;
        const mine = ++seq;
        try {
            const res = unwrap(
                await apiClient.GET("/api/v1/orgs/{orgId}/check-ins/{name}", {
                    params: { path: { orgId, name }, query: { machine: machine || undefined } },
                }),
            );
            if (mine !== seq) return;
            checkIn = res;
            loadError = null;
            missing = false;
        } catch (err) {
            if (mine !== seq || (background && checkIn)) return;
            missing = err instanceof ApiError && err.status === 404;
            loadError = errorMessage(err, "Failed to load the check-in.");
        }
    }
    $effect(() => {
        void load();
        return liveRefresh(() => load(true));
    });

    const waiting = $derived(checkIn?.state === "waiting");
    // Setting it up is live: its page turns over as the first ping lands.
    $effect(() => {
        if (waiting) return liveRefresh(() => load(true), 3000);
    });

    const clock = new TickingNow(1000);
    $effect(() => clock.start());

    async function setDisabled(disabled: boolean) {
        try {
            await patchCheckIn(orgId, name, { disabled });
        } catch (err) {
            toastError(err, `Couldn't ${disabled ? "disable" : "enable"} ${name}.`);
        }
        await load(true);
    }

    async function remove() {
        try {
            await deleteCheckIn(orgId, name);
        } catch (err) {
            toastError(err, `Couldn't delete ${name}.`);
            return;
        }
        await goto("/check-ins");
    }
</script>

<RequireOrg {user}>
    <PageContainer class="space-y-5">
        {#if missing}
            <EntityDetailHeader
                title={name}
                breadcrumbItems={[{ label: "Check-ins", href: "/check-ins" }, { label: name }]}
            />
            <EmptyState title="{name} doesn't exist" />
        {:else if loadError}
            <ErrorState
                title="Couldn't load the check-in"
                message={loadError}
                onRetry={() => load()}
            />
        {:else if checkIn}
            {@const c = checkIn}
            <EntityDetailHeader
                title={c.name}
                breadcrumbItems={[{ label: "Check-ins", href: "/check-ins" }, { label: c.name }]}
                meta={[
                    { label: statusLabel(c), color: TONE_TEXT[STATES[c.state].tone] },
                    ...(c.cron
                        ? [
                              {
                                  label: scheduleText(c.cron),
                                  title: `${c.cron} · ${c.timezone || "UTC"}`,
                              },
                          ]
                        : []),
                    ...(c.machine ? [{ label: c.machine }] : []),
                ]}
                secondaryAction={canEdit && !waiting
                    ? {
                          label: "Add machine",
                          icon: Plus,
                          onClick: () => goto(`/check-ins/new?name=${encodeURIComponent(name)}`),
                      }
                    : undefined}
                dropdownActions={canEdit
                    ? [
                          {
                              label: c.disabled ? "Enable" : "Disable",
                              icon: c.disabled ? CirclePlay : CirclePause,
                              onClick: () => setDisabled(!c.disabled),
                          },
                      ]
                    : []}
                deleteAction={canDelete
                    ? {
                          label: "Delete check-in",
                          modalTitle: `Delete ${c.name}?`,
                          modalDescription:
                              "Its ping history is deleted too. If a machine still pings it, it comes back empty.",
                          onDelete: remove,
                      }
                    : undefined}
            />

            {#if waiting}
                <FirstPing
                    {name}
                    {orgId}
                    origin={user?.instance.publicUrl || page.url.origin}
                    {canEdit}
                />
                <CheckInSettings checkIn={c} {orgId} {canEdit} onSaved={() => load(true)} />
            {:else}
                <PageTabs
                    tabs={[
                        { id: "pings", label: "Pings" },
                        { id: "settings", label: "Settings" },
                    ]}
                    activeTab={tab}
                    onChange={(id) => setParam("tab", id === "pings" ? "" : id)}
                    class="w-full"
                >
                    {#snippet children(id)}
                        {#if id === "pings"}
                            <CheckInPings
                                checkIn={c}
                                {machine}
                                {orgId}
                                {canEdit}
                                now={clock.now}
                                onMachine={(m) => void setParam("machine", m)}
                                onChanged={() => load(true)}
                                onSetSchedule={() => void setParam("tab", "settings")}
                            />
                        {:else}
                            <CheckInSettings
                                checkIn={c}
                                {orgId}
                                {canEdit}
                                onSaved={() => load(true)}
                            />
                        {/if}
                    {/snippet}
                </PageTabs>
            {/if}
        {/if}
    </PageContainer>
</RequireOrg>
