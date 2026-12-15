<script lang="ts">
    import { ChevronRight } from "@lucide/svelte";
    import { PageTitle } from "@runwisp/station-ui";
    import { refreshAll } from "$app/navigation";
    import { apiClient } from "#lib/api/client.js";
    import { toastError, unwrap, unwrapVoid } from "#lib/api/errors.js";
    import { SSO_RECENT_SIGNIN } from "#lib/auth/oidc.js";
    import { can } from "#lib/auth/permissions.js";
    import { toast } from "@runwisp/ui/utils/toast.svelte.js";
    import { AlertDialog, Button, Card, Input, PageContainer, Select } from "@runwisp/ui";
    import RequireOrg from "#lib/components/RequireOrg.svelte";
    import { untrack } from "svelte";
    import type { PageData } from "./$types";

    let { data }: { data: PageData } = $props();
    let user = $derived(data.user);
    let orgId = $derived(user?.activeOrgId ?? "");
    let orgName = $derived(user?.activeOrgName ?? "");
    let canManage = $derived(can(user?.permissions ?? [], "org.manage.settings"));
    let canReadAudit = $derived(can(user?.permissions ?? [], "org.manage.audit"));
    let canReadNotifications = $derived(can(user?.permissions ?? [], "notifications.read"));
    let canManageTokens = $derived(can(user?.permissions ?? [], "org.manage.tokens"));
    const links = $derived(
        [
            canReadNotifications && {
                href: "/settings/notifications",
                title: "Notifications",
            },
            canManageTokens && {
                href: "/settings/api-tokens",
                title: "API tokens",
            },
            canReadAudit && {
                href: "/settings/audit-log",
                title: "Audit log",
            },
        ].filter((l) => !!l),
    );
    let isOwner = $derived((user?.permissions ?? []).includes("*"));
    // The org's only owner can't leave; their own membership says so.
    let lastOwner = $derived(data.lastOwner);

    type Mode = "inherit" | "archive" | "stream" | "runner";

    let mode = $state<Mode>("inherit");
    let saved = $state<Mode>("inherit");
    let fallback = $state<Exclude<Mode, "inherit">>("archive");

    const MODES = {
        archive: "Upload when finished",
        stream: "Upload while running",
        runner: "Keep on runner",
    };
    const options = $derived([
        { value: "inherit", label: `Default (${MODES[fallback]})` },
        ...Object.entries(MODES).map(([value, label]) => ({ value, label })),
    ]);

    // Retention overrides; null (an empty field) follows the station default.
    type Retention = { runs: number | null; auditDays: number | null };
    let retention = $state<Retention>({ runs: null, auditDays: null });
    let savedRetention = $state<Retention>({ runs: null, auditDays: null });
    let retentionDefaults = $state({ runs: 0, auditDays: 0 });
    let savingRetention = $state(false);
    const retentionChanged = $derived(
        (retention.runs ?? null) !== savedRetention.runs ||
            (retention.auditDays ?? null) !== savedRetention.auditDays,
    );

    function seedRetention(body: { runs?: number; auditDays?: number }) {
        savedRetention = { runs: body.runs ?? null, auditDays: body.auditDays ?? null };
        retention = { ...savedRetention };
    }

    // Seed the forms from the load before the page renders.
    $effect.pre(() => {
        const { logStorage, retention: loaded, failures } = data;
        untrack(() => {
            if (logStorage) {
                mode = saved = logStorage.mode;
                fallback = logStorage.default;
            }
            if (loaded) {
                retentionDefaults = {
                    runs: loaded.runsDefault,
                    auditDays: loaded.auditDaysDefault,
                };
                seedRetention(loaded);
            }
            for (const f of failures) toastError(f.err, f.message);
        });
    });

    async function handleSaveRetention(event: SubmitEvent) {
        event.preventDefault();
        savingRetention = true;
        try {
            seedRetention(
                unwrap(
                    await apiClient.PUT("/api/v1/orgs/{orgId}/settings/retention", {
                        params: { path: { orgId } },
                        body: {
                            runs: retention.runs ?? undefined,
                            auditDays: retention.auditDays ?? undefined,
                        },
                    }),
                ),
            );
            toast.success("Changes saved");
        } catch (err) {
            toastError(err, "Couldn't save the retention settings.");
        } finally {
            savingRetention = false;
        }
    }

    // Follows the loaded org; editable, and re-seeds after a save refreshes it.
    let name = $derived(orgName);
    let saving = $state(false);
    let leaveOpen = $state(false);
    let leaving = $state(false);
    let deleteOpen = $state(false);
    let deletePassword = $state("");
    let deleteTyped = $state("");

    const nameChanged = $derived(!!name.trim() && name.trim() !== orgName);
    const generalChanged = $derived(nameChanged || mode !== saved);

    // One Save for the General card: sends only what changed.
    async function handleSaveGeneral(event: SubmitEvent) {
        event.preventDefault();
        saving = true;
        try {
            if (mode !== saved) {
                const body = unwrap(
                    await apiClient.PUT("/api/v1/orgs/{orgId}/settings/log-storage", {
                        params: { path: { orgId } },
                        body: { mode },
                    }),
                );
                saved = body.mode;
            }
            if (nameChanged) {
                unwrap(
                    await apiClient.PATCH("/api/v1/orgs/{orgId}", {
                        params: { path: { orgId } },
                        body: { name: name.trim() },
                    }),
                );
                await refreshAll();
            }
            toast.success("Changes saved");
        } catch (err) {
            toastError(err, "Couldn't save the settings.");
        } finally {
            saving = false;
        }
    }

    async function handleLeave() {
        leaving = true;
        try {
            unwrapVoid(
                await apiClient.POST("/api/v1/orgs/{orgId}/leave", { params: { path: { orgId } } }),
            );
            // The layout picks another org, or onboarding when none is left.
            window.location.href = "/";
        } catch (err) {
            toastError(err, "Couldn't leave the organization.");
            leaving = false;
            leaveOpen = false;
        }
    }

    async function handleDelete() {
        try {
            unwrapVoid(
                await apiClient.DELETE("/api/v1/orgs/{orgId}", {
                    params: { path: { orgId } },
                    body: deletePassword ? { password: deletePassword } : {},
                }),
            );
        } catch (err) {
            toastError(err, "Couldn't delete the organization.");
            throw err; // keeps the dialog open
        }
        // The layout picks another org, or onboarding when none is left.
        window.location.href = "/";
    }

    const canConfirmDelete = $derived(
        !!orgName && deleteTyped === orgName && (!user?.instance.hasPassword || !!deletePassword),
    );
</script>

<RequireOrg {user}>
    <!-- PageContainer's own max-w-7xl beats a max-w class passed to it, so the
         form column is narrowed inside it. -->
    <PageContainer>
        <div class="max-w-2xl space-y-5">
            <PageTitle title="Settings" />

            <form onsubmit={handleSaveGeneral}>
                <Card padding="lg">
                    <div class="space-y-5">
                        <h2 class="text-sm font-semibold text-on-surface">General</h2>
                        <Input
                            label="Name"
                            bind:value={name}
                            required
                            maxlength={128}
                            disabled={!canManage}
                            hint={canManage
                                ? undefined
                                : "Only members who manage the organization can rename it."}
                        />
                        {#if canManage}
                            <Select label="Log storage" bind:value={mode} {options} />
                            <div class="flex justify-end">
                                <Button
                                    type="submit"
                                    variant="primary"
                                    loading={saving}
                                    disabled={!generalChanged}
                                >
                                    Save changes
                                </Button>
                            </div>
                        {/if}
                    </div>
                </Card>
            </form>

            {#if canManage}
                <form onsubmit={handleSaveRetention}>
                    <Card padding="lg">
                        <div class="space-y-5">
                            <h2 class="text-sm font-semibold text-on-surface">Retention</h2>
                            <Input
                                type="number"
                                min={0}
                                label="Runs kept per task"
                                bind:value={retention.runs}
                                placeholder="Default ({retentionDefaults.runs})"
                            />
                            <Input
                                type="number"
                                min={0}
                                label="Audit log days"
                                bind:value={retention.auditDays}
                                placeholder="Default ({+retentionDefaults.auditDays.toFixed(1)})"
                                disabled={!canReadAudit}
                                hint={canReadAudit
                                    ? undefined
                                    : "Only members who manage the audit log can change this."}
                            />
                            <div class="flex justify-end">
                                <Button
                                    type="submit"
                                    variant="primary"
                                    loading={savingRetention}
                                    disabled={!retentionChanged}
                                >
                                    Save changes
                                </Button>
                            </div>
                        </div>
                    </Card>
                </form>
            {/if}

            <!-- The org's other settings pages, one row each. -->
            {#if links.length > 0}
                <Card padding="none" class="overflow-hidden">
                    <div class="divide-y divide-outline-faint">
                        {#each links as l (l.href)}
                            <a
                                href={l.href}
                                class="group flex items-center gap-4 px-6 py-4 hover:bg-surface-sunken/60"
                            >
                                <h2 class="min-w-0 flex-1 text-sm font-semibold text-on-surface">
                                    {l.title}
                                </h2>
                                <ChevronRight
                                    size={16}
                                    class="shrink-0 text-on-surface-faint group-hover:text-on-surface"
                                />
                            </a>
                        {/each}
                    </div>
                </Card>
            {/if}

            <section
                aria-labelledby="danger-zone"
                class="space-y-4 rounded-[3px] bg-surface-raised p-6 shadow-card"
            >
                <h2
                    id="danger-zone"
                    data-rw-heading
                    class="font-mono text-[11px] font-medium tracking-[0.14em] text-danger uppercase"
                >
                    Danger zone
                </h2>
                <div class="flex items-center justify-between gap-4">
                    <div>
                        <h3 class="font-semibold text-on-surface">Leave organization</h3>
                        <p class="mt-1 text-sm text-on-surface-muted">
                            {lastOwner
                                ? "You're its only owner. Make someone else an owner on the Members page first, or delete the organization."
                                : "You lose access right away, and your API tokens for it are revoked."}
                        </p>
                    </div>
                    <Button
                        variant="danger"
                        onclick={() => (leaveOpen = true)}
                        loading={leaving}
                        disabled={lastOwner}
                    >
                        Leave
                    </Button>
                </div>
                {#if isOwner}
                    <div
                        class="flex items-center justify-between gap-4 border-t border-outline pt-4"
                    >
                        <div>
                            <h3 class="font-semibold text-on-surface">Delete organization</h3>
                            <p class="mt-1 text-sm text-on-surface-muted">
                                Removes its runners, tasks, runs, log archives and members for good,
                                and disconnects its runners.
                            </p>
                        </div>
                        <Button
                            variant="danger"
                            onclick={() => {
                                deleteTyped = "";
                                deletePassword = "";
                                deleteOpen = true;
                            }}
                        >
                            Delete
                        </Button>
                    </div>
                {/if}
            </section>

            <AlertDialog
                bind:open={leaveOpen}
                title="Leave {orgName}?"
                confirmLabel="Leave"
                onConfirm={handleLeave}
            >
                <div class="text-on-surface-muted">You'll need a new invite to get back in.</div>
            </AlertDialog>

            {#if isOwner}
                <AlertDialog
                    bind:open={deleteOpen}
                    title="Delete {orgName}?"
                    confirmLabel="Delete organization"
                    confirmDisabled={!canConfirmDelete}
                    onConfirm={handleDelete}
                >
                    <!-- A form so Enter in either field deletes, like the button. -->
                    <form
                        class="space-y-4 text-on-surface-muted"
                        onsubmit={(e) => {
                            e.preventDefault();
                            if (canConfirmDelete) handleDelete().catch(() => {});
                        }}
                    >
                        <p>This can't be undone.</p>
                        <Input
                            label="Type {orgName} to confirm"
                            bind:value={deleteTyped}
                            autocomplete="off"
                        />
                        {#if user?.instance.hasPassword}
                            <Input
                                label="Your password"
                                type="password"
                                bind:value={deletePassword}
                                required
                                autocomplete="current-password"
                            />
                        {:else}
                            <p class="text-sm">{SSO_RECENT_SIGNIN}</p>
                        {/if}
                        <button type="submit" class="sr-only" tabindex="-1" aria-hidden="true"
                        ></button>
                    </form>
                </AlertDialog>
            {/if}
        </div>
    </PageContainer>
</RequireOrg>
