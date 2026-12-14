<script lang="ts">
    import { errorMessage } from "#lib/api/errors.js";
    import { page } from "$app/state";
    import { goto } from "$app/navigation";
    import { signup } from "#lib/auth/session.js";
    import { oidcStartUrl } from "#lib/auth/oidc.js";
    import { getPendingInvite } from "#lib/pending-invite.js";
    import { SetupNeeded, SignUp } from "@runwisp/station-ui";
    import type { PageData } from "./$types";

    let { data }: { data: PageData } = $props();

    // Only the invite page's "Create account to accept" carries ?invite=; a
    // plain signup ignores whatever invite this browser saved earlier.
    const inviteParam = page.url.searchParams.get("invite") ?? undefined;
    const invite = getPendingInvite(inviteParam);

    let error = $state<string | undefined>(undefined);
    let busy = $state(false);
    const authConfig = $derived(data.authConfig);
    // An unclaimed station only accepts its first account through the setup
    // link it logs at boot; without it the form could only fail.
    const needsSetupLink = $derived(
        !!authConfig?.needsSetup && !page.url.searchParams.get("setup"),
    );

    // The provider creates the account where signup allows it, so the
    // button carries the invite or setup token like the form does.
    function startSso() {
        const inviteToken = inviteParam;
        window.location.href = oidcStartUrl({
            invite: inviteToken,
            setup: page.url.searchParams.get("setup"),
            next: inviteToken ? `/invite/${inviteToken}` : undefined,
        });
    }

    async function handleSignUp(name: string, email: string, password: string) {
        busy = true;
        error = undefined;
        try {
            const inviteToken = inviteParam;
            // The first account's link (logged by the station at boot) carries ?setup=.
            const setupToken = page.url.searchParams.get("setup") ?? undefined;
            const result = await signup(email, password, name, inviteToken, setupToken);
            if (inviteToken) {
                window.location.href = `/invite/${inviteToken}`;
                return;
            }
            if (result.emailVerificationRequired) {
                goto(`/signup/success?email=${encodeURIComponent(email)}`);
            } else {
                // The station's first account starts with no org: onboarding
                // greets it as the owner rather than as someone awaiting an invite.
                window.location.href = setupToken ? "/onboarding?welcome=owner" : "/";
            }
        } catch (e: unknown) {
            error = errorMessage(e, "Sign up failed. Please try again later.");
        } finally {
            busy = false;
        }
    }
</script>

{#if needsSetupLink}
    <SetupNeeded onSetupCode={(code) => goto(`/signup?setup=${encodeURIComponent(code)}`)} />
{:else}
    <!-- The invite only works for its own address, so lock the email to it. -->
    <SignUp
        onSignUp={handleSignUp}
        {error}
        {busy}
        emailPrefill={invite?.email}
        emailLocked={!!invite?.email}
        namePrefill={invite?.name}
        subtitle={invite?.orgName
            ? `Create your account to join ${invite.orgName}`
            : authConfig?.needsSetup
              ? "Create the owner account for this station"
              : undefined}
        onLogin={() =>
            goto(inviteParam ? `/login?invite=${encodeURIComponent(inviteParam)}` : "/login")}
        ssoName={authConfig?.oidc.name}
        onSso={authConfig?.oidc.enabled && !authConfig.oidc.needsLicense ? startSso : undefined}
        passwordSignup={authConfig?.passwordLogin ?? true}
    />
{/if}
