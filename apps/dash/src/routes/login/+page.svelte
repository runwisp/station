<script lang="ts">
    import { errorMessage } from "#lib/api/errors.js";
    import { page } from "$app/state";
    import { ApiError, login, resendVerification } from "#lib/auth/session.js";
    import { goto } from "$app/navigation";
    import { clearPendingInvite, getPendingInvite } from "#lib/pending-invite.js";
    import { oidcErrorMessage, oidcStartUrl } from "#lib/auth/oidc.js";
    import { Login, SetupNeeded } from "@runwisp/station-ui";
    import type { PageData } from "./$types";

    let { data }: { data: PageData } = $props();

    // Only the invite page's "Sign in to accept" carries ?invite=; a plain
    // sign-in ignores whatever invite this browser saved earlier.
    const inviteParam = page.url.searchParams.get("invite");
    const invite = getPendingInvite(inviteParam);

    // Undefined when the station is unreachable: offer every link, as before.
    const authConfig = $derived(data.authConfig);
    const sso = $derived(authConfig?.oidc.enabled ? authConfig.oidc : undefined);
    const passwordLogin = $derived(authConfig?.passwordLogin ?? true);
    const canSignUp = $derived(
        passwordLogin &&
            (!authConfig ||
                authConfig.signupMode === "open" ||
                authConfig.needsSetup ||
                !!inviteParam),
    );

    // Set by the root layout when a session this browser held stopped working.
    const sessionEnded = page.url.searchParams.get("reason") === "session-ended";

    let error = $state<string | undefined>(undefined);
    let busy = $state(false);
    // The password was right and the account has two-factor sign-in.
    let codeRequired = $state(false);
    // A failed single sign-on comes back here with ?oidc_error=; shown until
    // the next password attempt.
    let triedPassword = $state(false);
    // An enterprise provider without a license key: its button would only
    // bounce back, so it is replaced by the reason.
    const ssoPaused = $derived(!!sso?.needsLicense);
    const ssoError = $derived(
        oidcErrorMessage(
            page.url.searchParams.get("oidc_error") ?? (ssoPaused ? "license" : null),
            sso?.name ?? "SSO",
        ),
    );

    function startSso() {
        const token = inviteParam;
        if (!token) clearPendingInvite();
        window.location.href = oidcStartUrl({
            invite: token,
            next: token ? `/invite/${token}` : page.url.searchParams.get("next"),
        });
    }

    // sameOriginPath is next when it is a path on this origin, else "/", so
    // ?next= can't bounce the user to another site. Resolved by the URL parser
    // rather than matched as text: it drops tabs and newlines and reads "\" as
    // "/", so "/\t/evil.com" means "//evil.com".
    function sameOriginPath(next: string | null): string {
        const target = next?.startsWith("/") ? new URL(next, window.location.origin) : undefined;
        return target?.origin === window.location.origin
            ? target.pathname + target.search + target.hash
            : "/";
    }

    async function handleLogin(email: string, password: string, code?: string) {
        busy = true;
        triedPassword = true;
        error = undefined;
        try {
            if (!(await login(email, password, code))) {
                codeRequired = true;
                return;
            }

            if (inviteParam) {
                window.location.href = `/invite/${inviteParam}`;
            } else {
                clearPendingInvite();
                // Back to the deep link that sent us here. Force reload to refresh session in layout.
                window.location.href = sameOriginPath(page.url.searchParams.get("next"));
            }
        } catch (e: unknown) {
            // Unverified: mail a fresh link (best effort, rate-limited) and
            // show the same "check your inbox" page signup does.
            // Other 403s (password sign-in turned off) are shown like any error.
            if (e instanceof ApiError && e.status === 403 && /verify/i.test(e.detail)) {
                await resendVerification(email).catch(() => {});
                goto(`/signup/success?email=${encodeURIComponent(email)}`);
                return;
            }
            error = errorMessage(e, "Sign-in failed. Check your email and password and try again.");
        } finally {
            busy = false;
        }
    }
</script>

{#if authConfig?.needsSetup}
    <SetupNeeded onSetupCode={(code) => goto(`/signup?setup=${encodeURIComponent(code)}`)} />
{:else}
    <Login
        onLogin={handleLogin}
        error={error ?? (triedPassword ? undefined : ssoError)}
        {busy}
        bind:codeRequired
        emailPrefill={invite?.email}
        subtitle={invite?.orgName
            ? `Sign in to join ${invite.orgName}`
            : sessionEnded
              ? "Your session ended. Sign in again."
              : undefined}
        onSignUp={canSignUp
            ? () =>
                  goto(
                      inviteParam ? `/signup?invite=${encodeURIComponent(inviteParam)}` : "/signup",
                  )
            : undefined}
        onForgotPassword={passwordLogin ? () => goto("/forgot-password") : undefined}
        ssoName={sso?.name}
        onSso={sso && !ssoPaused ? startSso : undefined}
        {passwordLogin}
    />
{/if}
