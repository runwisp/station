<script lang="ts">
    import { Ellipsis, Trash } from "@lucide/svelte";
    import { PageTitle } from "@runwisp/station-ui";
    import { refreshAll } from "$app/navigation";
    import { apiClient } from "#lib/api/client.js";
    import { toastError, unwrap, unwrapVoid } from "#lib/api/errors.js";
    import TwoFactorCard from "#lib/components/TwoFactorCard.svelte";
    import { oidcStartUrl, SSO_RECENT_SIGNIN } from "#lib/auth/oidc.js";
    import { toast } from "@runwisp/ui/utils/toast.svelte.js";
    import {
        AlertDialog,
        Avatar,
        Button,
        Card,
        Dropdown,
        Input,
        PageContainer,
        Toggle,
    } from "@runwisp/ui";
    import type { PageData } from "./$types";

    let { data }: { data: PageData } = $props();
    let user = $derived(data.user);

    // The address the account is moving to counts until its link is opened.
    const savedEmail = $derived(user?.pendingEmail ?? user?.email ?? "");

    let name = $state("");
    let email = $state("");
    let gravatar = $state(false);
    let currentPassword = $state("");
    let saving = $state(false);

    // Seed the form from the loaded user, and re-seed after a save refreshes it.
    $effect.pre(() => {
        if (!user) return;
        name = user.name ?? "";
        email = savedEmail;
        gravatar = !!user.image;
        currentPassword = "";
    });

    // The operator's account is linked to single sign-on only from here: the
    // station never links it by email at sign-in.
    const sso = $derived(data.authConfig?.oidc);
    const canLinkSSO = $derived(
        !!user?.instance.operator &&
            !!sso?.enabled &&
            !sso.needsLicense &&
            !user.instance.ssoLinked,
    );

    const typedEmail = $derived(email.trim().toLowerCase());
    // Going back to the address in force only cancels, so it needs no password.
    const emailChanged = $derived(!!user && typedEmail !== savedEmail && typedEmail !== user.email);
    const dirty = $derived(
        !!user &&
            (name !== (user.name ?? "") || typedEmail !== savedEmail || gravatar !== !!user.image),
    );

    let pwCurrent = $state("");
    let pwNew = $state("");
    let pwSaving = $state(false);

    async function handleChangePassword(event: SubmitEvent) {
        event.preventDefault();
        pwSaving = true;
        try {
            unwrap(
                await apiClient.POST("/api/v1/me/password", {
                    body: { currentPassword: pwCurrent, newPassword: pwNew },
                }),
            );
            pwCurrent = "";
            pwNew = "";
            toast.success("Password changed. Other sessions were signed out.");
        } catch (err) {
            toastError(err, "Couldn't change your password.");
        } finally {
            pwSaving = false;
        }
    }

    const deleteBlocked = $derived(
        data.deleteBlockedAsOperator
            ? "You're the station's operator. Run 'station set-operator' to hand that over first."
            : data.deleteBlockers.length
              ? `You're the last owner of ${data.deleteBlockers.map((o) => o.name).join(", ")}. Make someone else an owner first.`
              : undefined,
    );
    let deleteOpen = $state(false);
    let deletePassword = $state("");
    let deleteTyped = $state("");
    // Orgs where the user is the only member go with the account, so the
    // delete asks for the org's name (or a phrase, for several) like deleting
    // the org itself does.
    const deleteOrgs = $derived(data.deleteOrgs);
    const deletePhrase = $derived(
        deleteOrgs.length === 1 ? deleteOrgs[0].name : deleteOrgs.length ? "delete my account" : "",
    );
    const canConfirmDelete = $derived(
        deleteTyped === deletePhrase && (!user?.instance.hasPassword || !!deletePassword),
    );

    async function handleDeleteAccount() {
        try {
            unwrapVoid(
                await apiClient.POST("/api/v1/me/delete", {
                    body: deletePassword ? { password: deletePassword } : {},
                }),
            );
        } catch (err) {
            toastError(err, "Couldn't delete your account.");
            throw err; // keeps the dialog open
        }
        window.location.href = "/login";
    }

    async function handleSave(event: SubmitEvent) {
        event.preventDefault();
        saving = true;
        try {
            unwrap(
                await apiClient.PATCH("/api/v1/me", {
                    body: {
                        name,
                        email,
                        gravatar,
                        currentPassword: emailChanged ? currentPassword : undefined,
                    },
                }),
            );
            if (emailChanged && data.authConfig?.requireEmailVerification)
                toast.success("Check your inbox to verify the new email.");
            await refreshAll();
        } catch (err) {
            toastError(err, "Couldn't save your profile.");
        } finally {
            saving = false;
        }
    }
</script>

{#if user}
    <PageContainer>
        <div class="max-w-4xl space-y-5">
            <PageTitle title="Profile" />

            <form onsubmit={handleSave}>
                <Card padding="lg">
                    <div class="space-y-5">
                        <div class="flex items-center gap-4">
                            <!-- The saved avatar: a toggled Gravatar shows up after saving. -->
                            <Avatar name={name || user.email} src={user.image} size="lg" />
                            <Toggle bind:checked={gravatar} label="Use Gravatar" />
                            <div class="ml-auto">
                                <Dropdown
                                    triggerLabel="More actions"
                                    items={[
                                        {
                                            label: "Delete account",
                                            icon: Trash,
                                            danger: true,
                                            disabled: !!deleteBlocked,
                                            disabledReason: deleteBlocked,
                                            onClick: () => {
                                                deletePassword = "";
                                                deleteTyped = "";
                                                deleteOpen = true;
                                            },
                                        },
                                    ]}
                                >
                                    {#snippet trigger()}<Ellipsis
                                            size={18}
                                            strokeWidth={2}
                                        />{/snippet}
                                </Dropdown>
                            </div>
                        </div>
                        <Input label="Name" bind:value={name} required autocomplete="name" />
                        <Input
                            label="Email"
                            type="email"
                            bind:value={email}
                            required
                            autocomplete="email"
                            hint={user.pendingEmail && typedEmail === savedEmail
                                ? `Not confirmed yet. You still sign in with ${user.email}.`
                                : undefined}
                        />
                        {#if emailChanged && !user.instance.hasPassword}
                            <p class="text-sm text-on-surface-muted">{SSO_RECENT_SIGNIN}</p>
                        {:else if emailChanged}
                            <Input
                                label="Current password"
                                type="password"
                                bind:value={currentPassword}
                                required
                                autocomplete="current-password"
                            />
                        {/if}
                        <div class="flex justify-end">
                            <Button
                                type="submit"
                                variant="primary"
                                loading={saving}
                                disabled={!dirty}
                            >
                                Save changes
                            </Button>
                        </div>
                    </div>
                </Card>
            </form>

            {#if user.instance.hasPassword}
                <form onsubmit={handleChangePassword}>
                    <Card padding="lg">
                        <div class="space-y-5">
                            <h2 class="text-sm font-semibold text-on-surface">Password</h2>
                            <!-- Tells password managers whose password this is. -->
                            <input
                                type="text"
                                name="username"
                                autocomplete="username"
                                value={user.email}
                                readonly
                                hidden
                            />
                            <Input
                                label="Current password"
                                type="password"
                                bind:value={pwCurrent}
                                required
                                autocomplete="current-password"
                            />
                            <Input
                                label="New password"
                                type="password"
                                bind:value={pwNew}
                                required
                                minlength={8}
                                maxlength={72}
                                autocomplete="new-password"
                                hint="8 to 72 characters. Signs out your other sessions."
                            />
                            <div class="flex justify-end">
                                <Button
                                    type="submit"
                                    variant="secondary"
                                    loading={pwSaving}
                                    disabled={!pwCurrent || pwNew.length < 8}
                                >
                                    Change password
                                </Button>
                            </div>
                        </div>
                    </Card>
                </form>
            {/if}

            {#if user.instance.hasPassword && data.twoFactor}
                <TwoFactorCard status={data.twoFactor} username={user.email} />
            {/if}

            {#if canLinkSSO}
                <Card padding="lg">
                    <div class="flex items-center justify-between gap-4">
                        <h2 class="text-sm font-semibold text-on-surface">Single sign-on</h2>
                        <Button
                            variant="secondary"
                            onclick={() =>
                                (window.location.href = oidcStartUrl({ next: "/profile" }))}
                        >
                            Link {sso?.name}
                        </Button>
                    </div>
                </Card>
            {/if}

            <AlertDialog
                bind:open={deleteOpen}
                title="Delete your account?"
                confirmLabel="Delete account"
                confirmDisabled={!canConfirmDelete}
                onConfirm={handleDeleteAccount}
            >
                <!-- A form so Enter in the password field deletes, like the button. -->
                <form
                    class="space-y-4 text-on-surface-muted"
                    onsubmit={(e) => {
                        e.preventDefault();
                        if (canConfirmDelete) handleDeleteAccount().catch(() => {});
                    }}
                >
                    <p>
                        Your account, memberships and API tokens are removed. This can't be undone.
                    </p>
                    {#if deletePhrase}
                        <p>
                            You're the only member of {deleteOrgs.map((o) => o.name).join(", ")}, so
                            {deleteOrgs.length === 1 ? "it is" : "they are"} deleted too, with everything
                            in {deleteOrgs.length === 1 ? "it" : "them"}.
                        </p>
                        <Input
                            label="Type {deletePhrase} to confirm"
                            bind:value={deleteTyped}
                            autocomplete="off"
                        />
                    {/if}
                    {#if user.instance.hasPassword}
                        <Input
                            label="Password"
                            type="password"
                            bind:value={deletePassword}
                            required
                            autocomplete="current-password"
                        />
                    {:else}
                        <p class="text-sm">{SSO_RECENT_SIGNIN}</p>
                    {/if}
                    <button type="submit" class="sr-only" tabindex="-1" aria-hidden="true"></button>
                </form>
            </AlertDialog>
        </div>
    </PageContainer>
{/if}
