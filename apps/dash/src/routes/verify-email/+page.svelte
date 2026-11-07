<script lang="ts">
    import { errorMessage } from "#lib/api/errors.js";
    import { page } from "$app/state";
    import { afterNavigate, goto } from "$app/navigation";
    import { verifyEmail } from "#lib/auth/session.js";
    import { getPendingInvite } from "#lib/pending-invite.js";
    import { EmailVerification } from "@runwisp/station-ui";

    let status = $state<"loading" | "success" | "error">("loading");
    let errorText = $state<string | undefined>(undefined);

    // afterNavigate, not onMount: SvelteKit's replaceState throws if called
    // before the router has initialized on a fresh page load.
    afterNavigate(async ({ shallow, type }) => {
        if (shallow && type === "goto") return;

        const token = page.url.searchParams.get("token");
        const email = page.url.searchParams.get("email");
        // Strip the verification token from the URL so it can't linger in
        // history; we've already captured it above.
        if (page.url.search)
            goto(page.url.pathname, { shallow: true, replace: true, state: page.state });

        if (!token || !email) {
            status = "error";
            errorText = "Invalid or missing verification link.";
            return;
        }

        try {
            await verifyEmail(email, token);
            status = "success";
            // Verifying doesn't sign in: send them to sign in, then on to a
            // pending invite.
            const pendingInvite = getPendingInvite();
            const next = pendingInvite
                ? `?next=${encodeURIComponent(`/invite/${pendingInvite.token}`)}`
                : "";
            setTimeout(() => goto(`/login${next}`), 1500);
        } catch (e: unknown) {
            status = "error";
            errorText = errorMessage(e, "Verification failed. The link may be invalid or expired.");
        }
    });
</script>

<EmailVerification {status} errorMessage={errorText} onGoToLogin={() => goto("/login")} />
