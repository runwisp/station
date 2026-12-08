<script lang="ts">
    import { PageTitle } from "@runwisp/station-ui";
    import { refreshAll } from "$app/navigation";
    import { apiClient } from "#lib/api/client.js";
    import { toastError, unwrap, unwrapVoid } from "#lib/api/errors.js";
    import { can } from "#lib/auth/permissions.js";
    import { toast } from "@runwisp/ui/utils/toast.svelte.js";
    import {
        AlertDialog,
        Button,
        Card,
        Input,
        Link,
        LinkButton,
        PageContainer,
        Select,
    } from "@runwisp/ui";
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
    let isOwner = $derived((user?.permissions ?? []).includes("*"));
    // The org's only owner can't leave; their own membership says so.
    let lastOwner = $derived(data.lastOwner);

    type Mode = "inherit" | "archive" | "stream" | "runner";

    let mode = $state<Mode>("inherit");
    let saved = $state<Mode>("inherit");
    let fallback = $state<Exclude<Mode, "inherit">>("archive");

    const MODES = {
        archive: {
            label: "Upload when finished",
            description: "The runner uploads each log once its run ends.",
        },
        stream: {
            label: "Upload while running",
            description:
                "The runner also uploads new output every few seconds, so a log survives losing the runner mid-run.",
        },
        runner: {
            label: "Keep on runner",
            description: "Nothing is uploaded; logs are read from the runner while it is online.",
        },
    };
    const options = $derived([
        {
            value: "inherit",
            label: `Default (${MODES[fallback].label})`,
            description: "Follow this installation's default.",
        },
        ...Object.entries(MODES).map(([value, m]) => ({ value, ...m })),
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
                            <Select
                                label="Log storage"
                                bind:value={mode}
                                {options}
                                hint="Where run logs are kept. A task can pick its own; changes apply to runs started afterwards."
                            />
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
                            <div>
                                <h2 class="text-sm font-semibold text-on-surface">Retention</h2>
                                <p class="mt-1 text-sm text-on-surface-muted">
                                    Leave a field empty to follow this installation's default. 0
                                    keeps everything.
                                </p>
                            </div>
                            <Input
                                type="number"
                                min={0}
                                label="Runs kept per task"
                                bind:value={retention.runs}
                                placeholder="Default ({retentionDefaults.runs})"
                                hint="Older runs go to the trash as new ones start. A task's own retention wins."
                            />
                            <Input
                                type="number"
                                min={0}
                                label="Audit log days"
                                bind:value={retention.auditDays}
                                placeholder="Default ({+retentionDefaults.auditDays.toFixed(1)})"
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

            {#if canReadAudit}
                <Card padding="lg">
                    <div class="flex items-center justify-between gap-4">
                        <div>
                            <h2 class="text-sm font-semibold text-on-surface">Audit log</h2>
                            <p class="mt-1 text-sm text-on-surface-muted">
                                Who changed tasks, runners, members, roles, tokens and settings, and
                                who ran or stopped what.
                            </p>
                        </div>
                        <LinkButton variant="secondary" href="/settings/audit-log">View</LinkButton>
                    </div>
                </Card>
            {/if}

            {#if canReadNotifications}
                <Card padding="lg">
                    <div class="flex items-center justify-between gap-4">
                        <div>
                            <h2 class="text-sm font-semibold text-on-surface">Notifications</h2>
                            <p class="text-sm text-on-surface-muted">
                                What you're told about, and where: the inbox, Slack, email.
                            </p>
                        </div>
                        <LinkButton variant="secondary" href="/settings/notifications"
                            >Open</LinkButton
                        >
                    </div>
                </Card>
            {/if}

            {#if canManageTokens}
                <Card padding="lg">
                    <div class="flex items-center justify-between gap-4">
                        <div>
                            <h2 class="text-sm font-semibold text-on-surface">API tokens</h2>
                            <p class="mt-1 text-sm text-on-surface-muted">
                                For scripts and CI calling the Station API.
                            </p>
                        </div>
                        <LinkButton variant="secondary" href="/settings/api-tokens">Open</LinkButton
                        >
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
                            <p class="text-sm">
                                You sign in through single sign-on, so this needs a sign-in within
                                the last 10 minutes instead of a password. If it has been longer,
                                sign out and sign in again first.
                            </p>
                        {/if}
                        <button type="submit" class="sr-only" tabindex="-1" aria-hidden="true"
                        ></button>
                    </form>
                </AlertDialog>
            {/if}

            <p class="text-xs text-on-surface-muted">
                Update check: {user?.instance.updateCheckEnabled ? "on" : "off"} (set by the station operator).
                <Link href="/docs/monitoring#update-check" external>What it sends</Link>
            </p>
        </div>
    </PageContainer>
</RequireOrg>
