<script lang="ts">
    import { page } from "$app/state";
    import { goto } from "$app/navigation";
    import { EmailSent } from "@runwisp/station-ui";
    import { resendVerification } from "#lib/auth/session.js";
    import { onMount } from "svelte";

    let email = $state("");

    onMount(() => {
        const urlEmail = page.url.searchParams.get("email");
        if (!urlEmail) {
            goto("/signup");
        } else {
            email = urlEmail;
        }
    });
</script>

<EmailSent
    {email}
    onBackToLogin={() => goto("/login")}
    onResend={() => resendVerification(email)}
/>
