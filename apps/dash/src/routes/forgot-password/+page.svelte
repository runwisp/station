<script lang="ts">
    import { errorMessage } from "#lib/api/errors.js";
    import { forgotPassword } from "#lib/auth/session.js";
    import { goto } from "$app/navigation";
    import { ForgotPassword } from "@runwisp/station-ui";
    import type { PageData } from "./$types";

    let { data }: { data: PageData } = $props();

    // Undefined when the station is unreachable: offer the form, as before.
    const emailEnabled = $derived(data.authConfig?.emailEnabled ?? true);

    let error = $state<string | undefined>(undefined);
    let busy = $state(false);
    let success = $state(false);

    async function handleResetPassword(email: string) {
        busy = true;
        error = undefined;
        try {
            await forgotPassword(email);
            success = true;
        } catch (e: unknown) {
            error = errorMessage(e, "Failed to request password reset. Please try again later.");
        } finally {
            busy = false;
        }
    }
</script>

<ForgotPassword
    onResetPassword={handleResetPassword}
    {error}
    {busy}
    {success}
    {emailEnabled}
    onLogin={() => goto("/login")}
/>
