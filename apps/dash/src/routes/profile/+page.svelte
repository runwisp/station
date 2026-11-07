<script lang="ts">
    import { refreshAll } from "$app/navigation";
    import { apiClient } from "#lib/api/client.js";
    import { toastError, unwrap, unwrapVoid } from "#lib/api/errors.js";
    import { toast } from "@runwisp/ui/utils/toast.svelte.js";
    import {
        AlertDialog,
        Avatar,
        Button,
        Card,
        Input,
        PageContainer,
        PageHeader,
        Toggle,
    } from "@runwisp/ui";
    import type { PageData } from "./$types";

    let { data }: { data: PageData } = $props();
    let user = $derived(data.user);

    let name = $state("");
    let email = $state("");
    let gravatar = $state(false);
    let currentPassword = $state("");
    let saving = $state(false);

    // Seed the form from the loaded user, and re-seed after a save refreshes it.
    $effect.pre(() => {
        if (!user) return;
        name = user.name ?? "";
        email = user.email;
        gravatar = !!user.image;
        currentPassword = "";
    });

    const emailChanged = $derived(!!user && email.trim().toLowerCase() !== user.email);
    const dirty = $derived(
        !!user && (name !== (user.name ?? "") || emailChanged || gravatar !== !!user.image),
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

    let deleteOpen = $state(false);
    let deletePassword = $state("");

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
            toast.success(
                emailChanged && data.authConfig?.requireEmailVerification
                    ? "Profile saved. Check your inbox to verify the new email."
                    : "Profile saved",
            );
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
        <div class="max-w-2xl space-y-6">
            <PageHeader title="Profile" subtitle="How you appear to other members." />

            <form onsubmit={handleSave}>
                <Card padding="lg">
                    <div class="space-y-5">
                        <div class="flex items-center gap-4">
                            <!-- The saved avatar: a toggled Gravatar shows up after saving. -->
                            <Avatar name={name || user.email} src={user.image} size="lg" />
                            <Toggle
                                bind:checked={gravatar}
                                label="Use Gravatar"
                                description="Show the Gravatar for your email as your avatar."
                            />
                        </div>
                        <Input label="Name" bind:value={name} required autocomplete="name" />
                        <Input
                            label="Email"
                            type="email"
                            bind:value={email}
                            required
                            autocomplete="email"
                        />
                        {#if emailChanged && !user.instance.hasPassword}
                            <p class="text-sm text-on-surface-muted">
                                You sign in through single sign-on, so changing your email needs a
                                sign-in within the last 10 minutes. If it has been longer, sign out
                                and sign in again first.
                            </p>
                        {:else if emailChanged}
                            <Input
                                label="Current password"
                                type="password"
                                bind:value={currentPassword}
                                required
                                autocomplete="current-password"
                                hint="Required to change your email."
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
                            <h2 class="text-lg font-semibold text-on-surface">Password</h2>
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
                                    variant="primary"
                                    loading={pwSaving}
                                    disabled={!pwCurrent || pwNew.length < 8}
                                >
                                    Change password
                                </Button>
                            </div>
                        </div>
                    </Card>
                </form>
            {:else}
                <Card padding="lg">
                    <div class="space-y-2">
                        <h2 class="text-lg font-semibold text-on-surface">Password</h2>
                        <p class="text-sm text-on-surface-muted">
                            You sign in through single sign-on, so this account has no password to
                            change.
                        </p>
                    </div>
                </Card>
            {/if}

            <Card padding="lg">
                <div class="flex items-center justify-between gap-4">
                    <div>
                        <h2 class="text-lg font-semibold text-on-surface">Delete account</h2>
                        <p class="text-sm text-on-surface-muted">
                            Removes your account, your memberships and your API tokens, and every
                            organization where you are the only member. If you are the last owner of
                            an organization with other members, make someone else an owner first.
                        </p>
                        {#if data.deleteBlockers.length}
                            <p class="mt-2 text-sm text-danger">
                                You're the last owner of {data.deleteBlockers
                                    .map((o) => o.name)
                                    .join(", ")}.
                            </p>
                        {/if}
                    </div>
                    <Button
                        variant="danger"
                        disabled={data.deleteBlockers.length > 0}
                        onclick={() => {
                            deletePassword = "";
                            deleteOpen = true;
                        }}
                    >
                        Delete
                    </Button>
                </div>
            </Card>

            <AlertDialog
                bind:open={deleteOpen}
                title="Delete your account?"
                confirmLabel="Delete account"
                confirmDisabled={user.instance.hasPassword && !deletePassword}
                onConfirm={handleDeleteAccount}
            >
                <!-- A form so Enter in the password field deletes, like the button. -->
                <form
                    class="space-y-4 text-on-surface-muted"
                    onsubmit={(e) => {
                        e.preventDefault();
                        if (!user.instance.hasPassword || deletePassword)
                            handleDeleteAccount().catch(() => {});
                    }}
                >
                    <p>This can't be undone.</p>
                    {#if user.instance.hasPassword}
                        <Input
                            label="Password"
                            type="password"
                            bind:value={deletePassword}
                            required
                            autocomplete="current-password"
                        />
                    {:else}
                        <p class="text-sm">
                            You sign in through single sign-on, so this needs a sign-in within the
                            last 10 minutes instead of a password. If it has been longer, sign out
                            and sign in again first.
                        </p>
                    {/if}
                    <button type="submit" class="sr-only" tabindex="-1" aria-hidden="true"></button>
                </form>
            </AlertDialog>
        </div>
    </PageContainer>
{/if}
